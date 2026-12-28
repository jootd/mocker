// Package auth guards the admin: accounts for people, and access tokens for
// their agents and scripts. The mocks themselves are not behind it.
package auth

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jmoiron/sqlx"
)

const (
	iterations  = 600_000
	sessionLife = 30 * 24 * time.Hour
	tokenPrefix = "mocker_"
	inviteLife  = 7 * 24 * time.Hour
	minPassword = 8
	maxPassword = 1000

	maxFailures = 10 // per name
	maxPerIP    = 50 // over all names, as an office may share one address
	failWindow  = 5 * time.Minute
)

type Options struct {
	// Off lets everyone in.
	Off bool
	// Password, when set, is given to the admin account User at every start.
	User, Password string
	// BehindProxy reads the visitor's address from X-Forwarded-For, for the
	// limit on wrong passwords.
	BehindProxy bool
}

type Auth struct {
	db      *sqlx.DB
	off     bool
	proxied bool
	managed string // the account whose password comes from the environment

	// One hash at a time, so a flood of logins can't take the whole CPU.
	hashing sync.Mutex

	mu       sync.Mutex
	code     string
	failures map[string]failure
}

type failure struct {
	count int
	since time.Time
}

func New(ctx context.Context, db *sqlx.DB, o Options) (*Auth, error) {
	a := &Auth{db: db, off: o.Off, proxied: o.BehindProxy, failures: map[string]failure{}}
	if o.Off || o.Password == "" {
		return a, nil
	}
	a.managed = strings.TrimSpace(o.User)
	if a.managed == "" {
		a.managed = "admin"
	}
	if problem := checkName(a.managed); problem != "" {
		return nil, fmt.Errorf("MOCKER_USER: %s", problem)
	}
	if problem := checkPassword(o.Password); problem != "" {
		return nil, fmt.Errorf("MOCKER_PASSWORD: %s", problem)
	}
	u, err := a.byName(ctx, a.managed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = a.addUser(ctx, db, a.managed, o.Password, true)
		return a, err
	case err != nil:
		return nil, err
	}
	if !u.Admin {
		if _, err := db.ExecContext(ctx, `UPDATE user SET admin = 1 WHERE id = ?`, u.ID); err != nil {
			return nil, err
		}
	}
	if verify(u.Password, o.Password) {
		return a, nil
	}
	return a, a.setPassword(ctx, u.ID, o.Password, "")
}

func (a *Auth) Off() bool { return a.off }

// SetupCode returns the code that allows creating the first account, or ""
// when there are accounts. Only the server's log shows it, so a stranger who finds
// a fresh install can't claim it.
func (a *Auth) SetupCode(ctx context.Context) (string, error) {
	if a.off {
		return "", nil
	}
	var users int
	if err := a.db.GetContext(ctx, &users, `SELECT COUNT(*) FROM user`); err != nil || users > 0 {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.code == "" {
		a.code = strings.ToLower(rand.Text())
	}
	return a.code, nil
}

// User is a person who can log in.
type User struct {
	ID       int    `db:"id" json:"id"`
	Name     string `db:"name" json:"name"`
	Admin    bool   `db:"admin" json:"admin"`
	Created  int64  `db:"created" json:"created"`
	Password string `db:"password" json:"-"`
}

const userColumns = `user.id, user.name, user.admin, user.created, user.password`

func (a *Auth) byName(ctx context.Context, name string) (u User, err error) {
	err = a.db.GetContext(ctx, &u, `SELECT `+userColumns+` FROM user WHERE name = ?`, name)
	return u, err
}

func checkName(name string) string {
	if n := len([]rune(name)); n < 1 || n > 40 {
		return "Enter a name of up to 40 characters."
	}
	if strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return "Use letters, digits and punctuation only."
	}
	return ""
}

var errNameTaken = errors.New("name taken")

type execer interface {
	sqlx.QueryerContext
	sqlx.ExecerContext
}

func (a *Auth) addUser(ctx context.Context, tx execer, name, password string, admin bool) (int, error) {
	var taken int
	if err := sqlx.GetContext(ctx, tx, &taken, `SELECT COUNT(*) FROM user WHERE name = ?`, name); err != nil {
		return 0, err
	}
	if taken > 0 {
		return 0, errNameTaken
	}
	hash, err := a.hash(password)
	if err != nil {
		return 0, err
	}
	var id int
	err = sqlx.GetContext(ctx, tx, &id, `INSERT INTO user (name, password, admin, created) VALUES (?, ?, ?, ?) RETURNING id`, name, hash, admin, time.Now().Unix())
	return id, err
}

// ResetLink makes a one-time code for choosing a new password. The name may
// be left out when there is only one account.
func ResetLink(ctx context.Context, db *sqlx.DB, name string) (User, string, error) {
	var users []User
	if err := db.SelectContext(ctx, &users, `SELECT `+userColumns+` FROM user ORDER BY id`); err != nil {
		return User{}, "", err
	}
	if len(users) == 0 {
		return User{}, "", errors.New("there are no accounts yet. Start Mocker and open the link it prints")
	}
	var names []string
	for _, u := range users {
		if strings.EqualFold(u.Name, name) || name == "" && len(users) == 1 {
			code, err := newInvite(ctx, db, false, &u.ID)
			return u, code, err
		}
		names = append(names, u.Name)
	}
	return User{}, "", fmt.Errorf("say whose password to reset: mocker reset-password NAME. Accounts: %s", strings.Join(names, ", "))
}

type Invite struct {
	ID      int   `db:"id" json:"id"`
	Admin   bool  `db:"admin" json:"admin"`
	UserID  *int  `db:"user_id" json:"-"`
	Created int64 `db:"created" json:"created"`
	Expires int64 `db:"expires" json:"expires"`
}

func newInvite(ctx context.Context, db sqlx.ExecerContext, admin bool, userID *int) (string, error) {
	now := time.Now()
	if userID != nil { // only the newest link for a person works
		if _, err := db.ExecContext(ctx, `DELETE FROM invite WHERE user_id = ?`, *userID); err != nil {
			return "", err
		}
	}
	code := strings.ToLower(rand.Text())
	_, err := db.ExecContext(ctx, `INSERT INTO invite (hash, admin, user_id, created, expires) VALUES (?, ?, ?, ?, ?)`,
		digest(code), admin, userID, now.Unix(), now.Add(inviteLife).Unix())
	return code, err
}

func (a *Auth) findInvite(ctx context.Context, code string) (i Invite, err error) {
	err = a.db.GetContext(ctx, &i, `SELECT id, admin, user_id, created, expires FROM invite WHERE hash = ? AND expires >= ?`,
		digest(strings.ToLower(strings.TrimSpace(code))), time.Now().Unix())
	return i, err
}

// accept uses up an invite: it adds an account, or sets a new password.
func (a *Auth) accept(ctx context.Context, i Invite, name, password string) (int, error) {
	hash := ""
	if i.UserID != nil {
		var err error
		if hash, err = a.hash(password); err != nil {
			return 0, err
		}
	}
	tx, err := a.db.BeginTxx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM invite WHERE id = ?`, i.ID)
	if err != nil {
		return 0, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return 0, errors.Join(err, sql.ErrNoRows) // someone else just used it
	}
	var id int
	if i.UserID != nil {
		id = *i.UserID
		if err := savePassword(ctx, tx, id, hash, ""); err != nil {
			return 0, err
		}
	} else if id, err = a.addUser(ctx, tx, name, password, i.Admin); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func checkPassword(p string) string {
	switch {
	case len([]rune(p)) < minPassword:
		return fmt.Sprintf("Use at least %d characters.", minPassword)
	case len(p) > maxPassword:
		return "This password is too long."
	}
	return ""
}

func (a *Auth) hash(password string) (string, error) {
	a.hashing.Lock()
	defer a.hashing.Unlock()
	salt := make([]byte, 16)
	_, _ = rand.Read(salt)
	key, err := derive(password, salt, iterations)
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), err
}

// setPassword saves a new password and ends that person's sessions but keep.
func (a *Auth) setPassword(ctx context.Context, userID int, password, keep string) error {
	hash, err := a.hash(password)
	if err != nil {
		return err
	}
	tx, err := a.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := savePassword(ctx, tx, userID, hash, keep); err != nil {
		return err
	}
	return tx.Commit()
}

func savePassword(ctx context.Context, tx sqlx.ExecerContext, userID int, hash, keep string) error {
	if _, err := tx.ExecContext(ctx, `UPDATE user SET password = ? WHERE id = ?`, hash, userID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM session WHERE user_id = ? AND hash <> ?`, userID, digest(keep))
	return err
}

func derive(password string, salt []byte, n int) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, n, 32)
}

func verify(saved, password string) bool {
	parts := strings.Split(saved, "$")
	if len(parts) != 4 || parts[0] != "pbkdf2-sha256" {
		return false
	}
	n, err1 := strconv.Atoi(parts[1])
	salt, err2 := base64.RawStdEncoding.DecodeString(parts[2])
	want, err3 := base64.RawStdEncoding.DecodeString(parts[3])
	if err1 != nil || err2 != nil || err3 != nil || n < 1 {
		return false
	}
	got, err := derive(password, salt, n)
	return err == nil && subtle.ConstantTimeCompare(got, want) == 1
}

// nobody has a password that nothing matches. Checking it for unknown names
// takes as long as a real check, so the time doesn't reveal who has an account.
var nobody = fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", iterations, strings.Repeat("A", 22), strings.Repeat("A", 43))

// check returns the person if the password is right.
func (a *Auth) check(ctx context.Context, name, password string) (User, bool, error) {
	u, err := a.byName(ctx, strings.TrimSpace(name))
	if errors.Is(err, sql.ErrNoRows) {
		u.Password = nobody
	} else if err != nil {
		return u, false, err
	}
	if len(password) > maxPassword {
		return u, false, nil
	}
	a.hashing.Lock()
	defer a.hashing.Unlock()
	return u, verify(u.Password, password) && u.ID != 0, nil
}

// digest is enough for sessions and tokens: they are long and random.
func digest(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func (a *Auth) newSession(ctx context.Context, userID int) (string, error) {
	now := time.Now()
	if _, err := a.db.ExecContext(ctx, `DELETE FROM session WHERE expires < ?`, now.Unix()); err != nil {
		return "", err
	}
	secret := rand.Text() + rand.Text()
	_, err := a.db.ExecContext(ctx, `INSERT INTO session (hash, expires, user_id) VALUES (?, ?, ?)`, digest(secret), now.Add(sessionLife).Unix(), userID)
	return secret, err
}

// bySession returns nil when there is no such session.
func (a *Auth) bySession(ctx context.Context, secret string) (*User, error) {
	var u User
	err := a.db.GetContext(ctx, &u, `SELECT `+userColumns+` FROM session JOIN user ON user.id = session.user_id WHERE session.hash = ? AND session.expires >= ?`, digest(secret), time.Now().Unix())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &u, err
}

func (a *Auth) endSession(ctx context.Context, secret string) error {
	_, err := a.db.ExecContext(ctx, `DELETE FROM session WHERE hash = ?`, digest(secret))
	return err
}

// Token is an access token as listed; the secret is only shown when created.
type Token struct {
	ID       int    `db:"id" json:"id"`
	Name     string `db:"name" json:"name"`
	Created  int64  `db:"created" json:"created"`
	LastUsed int64  `db:"last_used" json:"lastUsed"` // 0 if never
}

func (a *Auth) tokens(ctx context.Context, userID int) ([]Token, error) {
	out := []Token{}
	err := a.db.SelectContext(ctx, &out, `SELECT id, name, created, last_used FROM token WHERE user_id = ? ORDER BY id`, userID)
	return out, err
}

func (a *Auth) newToken(ctx context.Context, userID int, name string) (Token, string, error) {
	t := Token{Name: name, Created: time.Now().Unix()}
	secret := tokenPrefix + rand.Text() + rand.Text()
	err := a.db.GetContext(ctx, &t.ID, `INSERT INTO token (name, hash, created, user_id) VALUES (?, ?, ?, ?) RETURNING id`, name, digest(secret), t.Created, userID)
	return t, secret, err
}

func (a *Auth) validToken(ctx context.Context, secret string) (bool, error) {
	if !strings.HasPrefix(secret, tokenPrefix) {
		return false, nil
	}
	var t Token
	err := a.db.GetContext(ctx, &t, `SELECT id, name, created, last_used FROM token WHERE hash = ?`, digest(secret))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// To the minute is enough, and saves a write on every call.
	if now := time.Now().Unix(); now-t.LastUsed >= 60 {
		_, err = a.db.ExecContext(ctx, `UPDATE token SET last_used = ? WHERE id = ?`, now, t.ID)
	}
	return true, err
}

// attempt counts a try before the secret is checked, so parallel guesses can't
// slip past the limit. It returns false when there were too many.
func (a *Auth) attempt(ip, name string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	for k, f := range a.failures {
		if now.Sub(f.since) > failWindow {
			delete(a.failures, k)
		}
	}
	limits := map[string]int{ip: maxPerIP, failureKey(ip, name): maxFailures}
	for k, limit := range limits {
		if a.failures[k].count >= limit {
			return false
		}
	}
	for k := range limits {
		f, ok := a.failures[k]
		if !ok {
			f.since = now
		}
		f.count++
		a.failures[k] = f
	}
	return true
}

// The digest keeps long made-up names from filling the memory.
func failureKey(ip, name string) string {
	return ip + " " + digest(strings.ToLower(strings.TrimSpace(name)))
}

func (a *Auth) succeeded(ip, name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.failures, failureKey(ip, name))
	if f, ok := a.failures[ip]; ok {
		f.count--
		a.failures[ip] = f
	}
}
