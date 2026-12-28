package auth

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const cookieName = "mocker_session"

// Login guards the admin API: a session cookie or an access token will do.
func (a *Auth) Login(next http.Handler) http.Handler { return a.require(next, true) }

// Token guards the MCP server. Browsers send cookies on their own but never a
// token, so no web page can drive the tools.
func (a *Auth) Token(next http.Handler) http.Handler { return a.require(next, false) }

func (a *Auth) require(next http.Handler, cookies bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.off {
			if rebound(r) {
				fail(w, http.StatusForbidden, "Without a login, Mocker only answers on localhost.", nil)
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		ok, err := false, error(nil)
		if scheme, secret, _ := strings.Cut(r.Header.Get("Authorization"), " "); strings.EqualFold(scheme, "Bearer") {
			ok, err = a.validToken(r.Context(), strings.TrimSpace(secret))
		} else if cookies {
			var me *User
			me, err = a.fromCookie(r)
			ok = me != nil
		}
		switch {
		case err != nil:
			broken(w, r, err)
		case ok:
			next.ServeHTTP(w, r)
		default:
			w.Header().Set("WWW-Authenticate", `Bearer realm="mocker"`)
			message := "Log in, or send an access token: Authorization: Bearer mocker_..."
			if !cookies {
				message = "This needs an access token: Authorization: Bearer mocker_... Create one in Mocker under Connect an AI agent."
			}
			fail(w, http.StatusUnauthorized, message, nil)
		}
	})
}

// rebound spots a web page that points its own domain at this computer to get
// around the browser's origin checks.
func rebound(r *http.Request) bool {
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok {
		return false
	}
	local, err := netip.ParseAddrPort(addr.String())
	if err != nil || !local.Addr().Unmap().IsLoopback() {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err != nil || !ip.IsLoopback()
}

// fromCookie returns the person logged in, or nil.
func (a *Auth) fromCookie(r *http.Request) (*User, error) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return nil, nil
	}
	return a.bySession(r.Context(), c.Value)
}

type personHandler func(w http.ResponseWriter, r *http.Request, me User)

// Handler serves login, accounts, invites and tokens.
func (a *Auth) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /status", a.status)
	mux.HandleFunc("POST /setup", a.setup)
	mux.HandleFunc("POST /login", a.login)
	mux.HandleFunc("POST /logout", a.logout)
	mux.HandleFunc("POST /invite/check", a.checkInvite)
	mux.HandleFunc("POST /invite/accept", a.acceptInvite)

	// A token must not be able to make more tokens, or it can't be revoked.
	person := func(pattern string, adminOnly bool, h personHandler) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			me, err := a.fromCookie(r)
			switch {
			case a.off:
				fail(w, http.StatusBadRequest, "Login is turned off.", nil)
			case err != nil:
				broken(w, r, err)
			case me == nil:
				fail(w, http.StatusUnauthorized, "Log in first.", nil)
			case adminOnly && !me.Admin:
				fail(w, http.StatusForbidden, "Only admins can manage people.", nil)
			default:
				h(w, r, *me)
			}
		})
	}
	person("PUT /name", false, a.changeName)
	person("PUT /password", false, a.changePassword)
	person("GET /tokens", false, a.listTokens)
	person("POST /tokens", false, a.createToken)
	person("DELETE /tokens/{id}", false, a.removeToken)

	person("GET /people", true, a.people)
	person("PUT /people/{id}", true, a.changeRole)
	person("DELETE /people/{id}", true, a.removePerson)
	person("POST /people/{id}/reset", true, a.resetPerson)
	person("POST /invites", true, a.createInvite)
	person("DELETE /invites/{id}", true, a.removeInvite)
	return mux
}

type status struct {
	State   string `json:"state"` // setup, login or ready
	Off     bool   `json:"off"`
	Managed bool   `json:"managed"` // this person's password is set by MOCKER_PASSWORD
	Me      *User  `json:"me"`
}

func (a *Auth) status(w http.ResponseWriter, r *http.Request) {
	out := status{State: "ready", Off: a.off}
	if !a.off {
		code, err := a.SetupCode(r.Context())
		if err == nil {
			out.Me, err = a.fromCookie(r)
		}
		if err != nil {
			broken(w, r, err)
			return
		}
		if code != "" {
			out.State = "setup"
		} else if out.Me == nil {
			out.State = "login"
		} else {
			out.Managed = a.isManaged(*out.Me)
		}
	}
	send(w, http.StatusOK, out)
}

func (a *Auth) isManaged(u User) bool { return a.managed != "" && strings.EqualFold(u.Name, a.managed) }

// clientIP says who is asking, for the limit on wrong passwords. Anyone can
// send X-Forwarded-For, so only the last address in it counts, which the proxy
// itself added, and only if the request came from a private network.
func (a *Auth) clientIP(r *http.Request) string {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	ip := peer.Addr().Unmap()
	if sent := r.Header.Values("X-Forwarded-For"); a.proxied && len(sent) > 0 && (ip.IsPrivate() || ip.IsLoopback()) {
		list := strings.Split(sent[len(sent)-1], ",")
		if real, err := netip.ParseAddr(strings.TrimSpace(list[len(list)-1])); err == nil {
			ip = real.Unmap()
		}
	}
	if ip.Is6() {
		// One customer usually gets a whole /64 and could use a new address each time.
		if net, err := ip.WithZone("").Prefix(64); err == nil {
			return net.String()
		}
	}
	return ip.String()
}

const tooMany = "Too many tries. Wait five minutes and try again."

func problems(pairs ...string) map[string]string {
	out := map[string]string{}
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			out[pairs[i]] = pairs[i+1]
		}
	}
	return out
}

func unprocessable(w http.ResponseWriter, fields map[string]string) {
	fail(w, http.StatusUnprocessableEntity, "Some fields need attention.", fields)
}

const nameTaken = "Someone already has this name."

func (a *Auth) setup(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code, Name, Password string }
	if !read(w, r, &in) {
		return
	}
	code, err := a.SetupCode(r.Context())
	if err != nil {
		broken(w, r, err)
		return
	}
	if code == "" {
		fail(w, http.StatusConflict, "Mocker is already set up. Reload the page to log in.", nil)
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if p := problems("name", checkName(in.Name), "password", checkPassword(in.Password)); len(p) > 0 {
		unprocessable(w, p)
		return
	}
	ip := a.clientIP(r)
	if !a.attempt(ip, "") {
		fail(w, http.StatusTooManyRequests, tooMany, nil)
		return
	}
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(strings.TrimSpace(in.Code))), []byte(code)) != 1 {
		unprocessable(w, problems("code", "This isn't the code in Mocker's output."))
		return
	}
	id, err := a.addUser(r.Context(), a.db, in.Name, in.Password, true)
	if err != nil {
		broken(w, r, err)
		return
	}
	a.succeeded(ip, "")
	a.start(w, r, id)
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, Password string }
	if !read(w, r, &in) {
		return
	}
	ip := a.clientIP(r)
	if !a.attempt(ip, in.Name) {
		fail(w, http.StatusTooManyRequests, tooMany, nil)
		return
	}
	u, ok, err := a.check(r.Context(), in.Name, in.Password)
	if err != nil {
		broken(w, r, err)
		return
	}
	if !ok {
		unprocessable(w, problems("password", "Wrong name or password."))
		return
	}
	a.succeeded(ip, in.Name)
	a.start(w, r, u.ID)
}

const badInvite = "This link has been used or has expired. Ask for a new one."

func (a *Auth) checkInvite(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	if !read(w, r, &in) {
		return
	}
	i, err := a.findInvite(r.Context(), in.Code)
	var name string
	if err == nil && i.UserID != nil {
		err = a.db.GetContext(r.Context(), &name, `SELECT name FROM user WHERE id = ?`, *i.UserID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, http.StatusNotFound, badInvite, nil)
		return
	}
	if err != nil {
		broken(w, r, err)
		return
	}
	send(w, http.StatusOK, map[string]any{"reset": i.UserID != nil, "name": name})
}

func (a *Auth) acceptInvite(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code, Name, Password string }
	if !read(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	i, err := a.findInvite(r.Context(), in.Code)
	if err == nil {
		p := problems("password", checkPassword(in.Password))
		if i.UserID == nil {
			p = problems("name", checkName(in.Name), "password", checkPassword(in.Password))
		}
		if len(p) > 0 {
			unprocessable(w, p)
			return
		}
		var id int
		if id, err = a.accept(r.Context(), i, in.Name, in.Password); err == nil {
			a.start(w, r, id)
			return
		}
	}
	switch {
	case errors.Is(err, errNameTaken):
		unprocessable(w, problems("name", nameTaken))
	case errors.Is(err, sql.ErrNoRows):
		fail(w, http.StatusNotFound, badInvite, nil)
	default:
		broken(w, r, err)
	}
}

// start logs this browser in.
func (a *Auth) start(w http.ResponseWriter, r *http.Request, userID int) {
	secret, err := a.newSession(r.Context(), userID)
	if err != nil {
		broken(w, r, err)
		return
	}
	setCookie(w, r, secret, int(sessionLife.Seconds()))
	w.WriteHeader(http.StatusNoContent)
}

func setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, MaxAge: maxAge,
		Path:     "/_mocker", // never sent to the mocks
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}

func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	var in struct{}
	if !read(w, r, &in) {
		return
	}
	if c, err := r.Cookie(cookieName); err == nil {
		if err := a.endSession(r.Context(), c.Value); err != nil {
			broken(w, r, err)
			return
		}
	}
	setCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (a *Auth) changeName(w http.ResponseWriter, r *http.Request, me User) {
	var in struct{ Name string }
	if !read(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if a.isManaged(me) {
		fail(w, http.StatusConflict, "This account is set by MOCKER_PASSWORD, so its name can't change.", nil)
		return
	}
	if p := problems("name", checkName(name)); len(p) > 0 {
		unprocessable(w, p)
		return
	}
	res, err := a.db.ExecContext(r.Context(), `UPDATE user SET name = ? WHERE id = ? AND NOT EXISTS (SELECT 1 FROM user WHERE name = ? AND id <> ?)`, name, me.ID, name, me.ID)
	changed(w, r, res, err, func() { unprocessable(w, problems("name", nameTaken)) })
}

// changed answers 204, or calls none when no row was affected.
func changed(w http.ResponseWriter, r *http.Request, res sql.Result, err error, none func()) {
	var n int64
	if err == nil {
		n, err = res.RowsAffected()
	}
	switch {
	case err != nil:
		broken(w, r, err)
	case n == 0:
		none()
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *Auth) changePassword(w http.ResponseWriter, r *http.Request, me User) {
	var in struct{ Current, Password string }
	if !read(w, r, &in) {
		return
	}
	if a.isManaged(me) {
		fail(w, http.StatusConflict, "The password is set by MOCKER_PASSWORD. Change it there and restart Mocker.", nil)
		return
	}
	if p := problems("password", checkPassword(in.Password)); len(p) > 0 {
		unprocessable(w, p)
		return
	}
	ip := a.clientIP(r)
	if !a.attempt(ip, me.Name) {
		fail(w, http.StatusTooManyRequests, tooMany, nil)
		return
	}
	_, ok, err := a.check(r.Context(), me.Name, in.Current)
	if err == nil && !ok {
		unprocessable(w, problems("current", "Wrong password."))
		return
	}
	if err == nil {
		a.succeeded(ip, me.Name)
		c, _ := r.Cookie(cookieName) // there is one: the route needs a session
		err = a.setPassword(r.Context(), me.ID, in.Password, c.Value)
	}
	if err != nil {
		broken(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func gone(w http.ResponseWriter) func() {
	return func() { fail(w, http.StatusNotFound, "This no longer exists. Reload the page.", nil) }
}

func (a *Auth) people(w http.ResponseWriter, r *http.Request, _ User) {
	users, invites := []User{}, []Invite{}
	err := a.db.SelectContext(r.Context(), &users, `SELECT `+userColumns+` FROM user ORDER BY name`)
	if err == nil {
		err = a.db.SelectContext(r.Context(), &invites, `SELECT id, admin, user_id, created, expires FROM invite WHERE user_id IS NULL AND expires >= ? ORDER BY id`, time.Now().Unix())
	}
	if err != nil {
		broken(w, r, err)
		return
	}
	send(w, http.StatusOK, map[string]any{"people": users, "invites": invites})
}

// other reads the id of the person to change. Admins can't change themselves,
// so there is always one left.
func other(w http.ResponseWriter, r *http.Request, me User) (int, bool) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		gone(w)()
		return 0, false
	}
	if id == me.ID {
		fail(w, http.StatusConflict, "You can't do this to your own account. Ask another admin.", nil)
		return 0, false
	}
	return id, true
}

// The acting admin must still be one when the change happens: two admins could
// be removing each other.
const stillAdmin = ` AND EXISTS (SELECT 1 FROM user u WHERE u.id = ? AND u.admin = 1)`

func (a *Auth) changeRole(w http.ResponseWriter, r *http.Request, me User) {
	var in struct{ Admin bool }
	if !read(w, r, &in) {
		return
	}
	if id, ok := other(w, r, me); ok {
		res, err := a.db.ExecContext(r.Context(), `UPDATE user SET admin = ? WHERE id = ?`+stillAdmin, in.Admin, id, me.ID)
		changed(w, r, res, err, gone(w))
	}
}

func (a *Auth) removePerson(w http.ResponseWriter, r *http.Request, me User) {
	if id, ok := other(w, r, me); ok {
		// Sessions and tokens go with the account.
		res, err := a.db.ExecContext(r.Context(), `DELETE FROM user WHERE id = ?`+stillAdmin, id, me.ID)
		changed(w, r, res, err, gone(w))
	}
}

func (a *Auth) resetPerson(w http.ResponseWriter, r *http.Request, me User) {
	id, ok := other(w, r, me)
	if !ok {
		return
	}
	var u User
	err := a.db.GetContext(r.Context(), &u, `SELECT `+userColumns+` FROM user WHERE id = ?`, id)
	if errors.Is(err, sql.ErrNoRows) {
		gone(w)()
		return
	}
	if err == nil && a.isManaged(u) {
		fail(w, http.StatusConflict, "This password is set by MOCKER_PASSWORD. Change it there and restart Mocker.", nil)
		return
	}
	a.sendInvite(w, r, false, &id, err)
}

func (a *Auth) createInvite(w http.ResponseWriter, r *http.Request, _ User) {
	var in struct{ Admin bool }
	if read(w, r, &in) {
		a.sendInvite(w, r, in.Admin, nil, nil)
	}
}

func (a *Auth) sendInvite(w http.ResponseWriter, r *http.Request, admin bool, userID *int, err error) {
	var code string
	if err == nil {
		code, err = newInvite(r.Context(), a.db, admin, userID)
	}
	if err != nil {
		broken(w, r, err)
		return
	}
	send(w, http.StatusCreated, map[string]string{"code": code})
}

func (a *Auth) removeInvite(w http.ResponseWriter, r *http.Request, _ User) {
	res, err := a.db.ExecContext(r.Context(), `DELETE FROM invite WHERE id = ?`, r.PathValue("id"))
	changed(w, r, res, err, gone(w))
}

func (a *Auth) listTokens(w http.ResponseWriter, r *http.Request, me User) {
	list, err := a.tokens(r.Context(), me.ID)
	if err != nil {
		broken(w, r, err)
		return
	}
	send(w, http.StatusOK, list)
}

func (a *Auth) createToken(w http.ResponseWriter, r *http.Request, me User) {
	var in struct{ Name string }
	if !read(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 60 {
		fail(w, http.StatusUnprocessableEntity, "Some fields need attention.", map[string]string{"name": "Enter a name of up to 60 characters."})
		return
	}
	t, secret, err := a.newToken(r.Context(), me.ID, name)
	if err != nil {
		broken(w, r, err)
		return
	}
	send(w, http.StatusCreated, struct {
		Token
		Secret string `json:"secret"`
	}{t, secret})
}

func (a *Auth) removeToken(w http.ResponseWriter, r *http.Request, me User) {
	res, err := a.db.ExecContext(r.Context(), `DELETE FROM token WHERE id = ? AND user_id = ?`, r.PathValue("id"), me.ID)
	changed(w, r, res, err, gone(w))
}

// read insists on JSON, which a form on another site can't send.
func read(w http.ResponseWriter, r *http.Request, into any) bool {
	ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	if !strings.EqualFold(strings.TrimSpace(ct), "application/json") {
		fail(w, http.StatusUnsupportedMediaType, "Send Content-Type: application/json.", nil)
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(into); err != nil {
		fail(w, http.StatusBadRequest, "The request is not valid JSON.", nil)
		return false
	}
	return true
}

func broken(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("auth: %s %s: %v", r.Method, r.URL.Path, err)
	fail(w, http.StatusInternalServerError, "Something went wrong on the server. See its log for details.", nil)
}

func fail(w http.ResponseWriter, code int, message string, fields map[string]string) {
	send(w, code, map[string]any{"message": message, "fields": fields})
}

func send(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}
