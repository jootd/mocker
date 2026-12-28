package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jootd/mocker/auth"
	"github.com/jootd/mocker/database"
)

// person is a browser: it keeps the session cookie.
type person struct {
	server
	cookie string
}

func (p *person) call(method, path, body string, headers ...string) (int, string) {
	p.t.Helper()
	req, _ := http.NewRequest(method, p.URL+"/_mocker"+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if p.cookie != "" {
		req.Header.Set("Cookie", p.cookie)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	if h := req.Header.Get("Host"); h != "" {
		req.Host = h
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	for _, c := range resp.Cookies() {
		if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/_mocker" {
			p.t.Errorf("weak cookie: %+v", c)
		}
		p.cookie = c.Name + "=" + c.Value
	}
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (p *person) want(status int, contains, method, path, body string, headers ...string) string {
	p.t.Helper()
	got, text := p.call(method, path, body, headers...)
	if got != status || !strings.Contains(text, contains) {
		p.t.Errorf("%s %s: got %d %s, want %d with %q", method, path, got, text, status, contains)
	}
	return text
}

const listTools = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`

func TestLogin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	ctx := context.Background()
	db, err := database.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	guard, err := auth.New(ctx, db, auth.Options{})
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHandler(ctx, db, guard, "https://mocks.example.com")
	if err != nil {
		t.Fatal(err)
	}
	s := serve(t, h)
	a := &person{server: s}

	// Nothing works before setup, and only the code in the log unlocks it.
	a.want(200, `"state":"setup"`, "GET", "/api/auth/status", "")
	a.want(401, "Log in", "GET", "/api/projects", "")
	a.want(401, "access token", "POST", "/mcp", listTools)
	a.want(422, "output", "POST", "/api/auth/setup", `{"code":"guess","name":"Ana","password":"correct horse"}`)
	code, err := guard.SetupCode(ctx)
	if err != nil || len(code) < 20 {
		t.Fatalf("%q %v", code, err)
	}
	a.want(422, "8 characters", "POST", "/api/auth/setup", `{"code":"`+code+`","name":"Ana","password":"short"}`)
	a.want(415, "", "POST", "/api/auth/setup", `{}`, "Content-Type", "text/plain")
	a.want(204, "", "POST", "/api/auth/setup", `{"code":"`+code+`","name":"Ana","password":"correct horse"}`)
	a.want(200, `"state":"ready"`, "GET", "/api/auth/status", "")
	a.want(201, "shop", "POST", "/api/projects", `{"name":"shop"}`)
	a.want(409, "already", "POST", "/api/auth/setup", `{"code":"`+code+`","name":"Eve","password":"another one"}`)

	// Mocks stay open.
	s.want("GET", "/shop/x", "", 404, "endpoint_not_found")

	b := &person{server: s}
	b.want(200, `"state":"login"`, "GET", "/api/auth/status", "")
	b.want(422, "Wrong name or password", "POST", "/api/auth/login", `{"name":"Ana","password":"nope"}`)
	b.want(422, "Wrong name or password", "POST", "/api/auth/login", `{"name":"Nobody","password":"correct horse"}`)
	b.want(204, "", "POST", "/api/auth/login", `{"name":"ana","password":"correct horse"}`)
	b.want(200, "shop", "GET", "/api/projects", "")

	// Tokens open the API and MCP, but can't manage access.
	var tok struct {
		ID     int
		Secret string
	}
	_ = json.Unmarshal([]byte(a.want(201, "mocker_", "POST", "/api/auth/tokens", `{"name":"agent"}`)), &tok)
	bearer := []string{"Authorization", "Bearer " + tok.Secret}
	c := &person{server: s}
	c.want(200, "shop", "GET", "/api/projects", "", bearer...)
	c.want(200, "put_endpoint", "POST", "/mcp", listTools, bearer...)
	c.want(200, "https://mocks.example.com/shop", "POST", "/mcp", `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_mocks","arguments":{}}}`, bearer...)
	c.want(200, "put_endpoint", "POST", "/mcp", listTools, append(bearer, "Host", "mocks.example.com")...)
	c.want(401, "", "GET", "/api/auth/tokens", "", bearer...)
	c.want(401, "", "GET", "/api/projects", "", "Authorization", "Bearer mocker_wrong")
	a.want(401, "access token", "POST", "/mcp", listTools) // a cookie is not enough
	if text := a.want(200, "agent", "GET", "/api/auth/tokens", ""); strings.Contains(text, tok.Secret) || strings.Contains(text, `"lastUsed":0`) {
		t.Errorf("tokens: %s", text)
	}
	a.want(204, "", "DELETE", "/api/auth/tokens/1", "")
	c.want(401, "", "GET", "/api/projects", "", bearer...)

	// A new password ends the other sessions, not this one.
	a.want(422, "Wrong", "PUT", "/api/auth/password", `{"current":"x","password":"battery staple"}`)
	a.want(204, "", "PUT", "/api/auth/password", `{"current":"correct horse","password":"battery staple"}`)
	a.want(200, "", "GET", "/api/projects", "")
	b.want(401, "", "GET", "/api/projects", "")

	old := a.cookie
	a.want(204, "", "POST", "/api/auth/logout", `{}`)
	a.cookie = old
	a.want(401, "", "GET", "/api/projects", "")

	// The secrets themselves are not in the file.
	raw, _ := os.ReadFile(path)
	wal, _ := os.ReadFile(path + "-wal")
	for _, secret := range []string{"battery staple", tok.Secret, strings.SplitN(old, "=", 2)[1]} {
		if strings.Contains(string(raw)+string(wal), secret) {
			t.Errorf("%q is stored as is", secret)
		}
	}

	// A forgotten password: the link works once.
	u, reset, err := auth.ResetLink(ctx, db, "")
	if err != nil || u.Name != "Ana" {
		t.Fatal(u, err)
	}
	a.want(200, `"name":"Ana"`, "POST", "/api/auth/invite/check", `{"code":"`+reset+`"}`)
	a.want(204, "", "POST", "/api/auth/invite/accept", `{"code":"`+reset+`","password":"third password"}`)
	a.want(200, `"name":"Ana"`, "GET", "/api/auth/status", "")
	a.want(404, "used", "POST", "/api/auth/invite/accept", `{"code":"`+reset+`","password":"third password"}`)
}

func TestTeam(t *testing.T) {
	s := startWith(t, filepath.Join(t.TempDir(), "m.db"), auth.Options{User: "Ana", Password: "ana's password"})
	ana, ben, cat := &person{server: s}, &person{server: s}, &person{server: s}
	ana.want(204, "", "POST", "/api/auth/login", `{"name":"Ana","password":"ana's password"}`)
	invite := func(by *person, path, body string) string {
		t.Helper()
		var out struct{ Code string }
		_ = json.Unmarshal([]byte(by.want(201, "code", "POST", path, body)), &out)
		return out.Code
	}

	code := invite(ana, "/api/auth/invites", `{"admin":false}`)
	ben.want(200, `"reset":false`, "POST", "/api/auth/invite/check", `{"code":"`+code+`"}`)
	ben.want(422, "already has", "POST", "/api/auth/invite/accept", `{"code":"`+code+`","name":"ANA","password":"ben's password"}`)
	ben.want(204, "", "POST", "/api/auth/invite/accept", `{"code":"`+code+`","name":"Ben","password":"ben's password"}`)
	cat.want(404, "used", "POST", "/api/auth/invite/accept", `{"code":"`+code+`","name":"Cat","password":"cat's password"}`)

	// Members edit mocks, but don't manage people.
	ben.want(201, "", "POST", "/api/projects", `{"name":"shop"}`)
	for _, c := range [][2]string{{"GET", "/people"}, {"POST", "/invites"}, {"DELETE", "/people/1"}, {"PUT", "/people/2"}, {"POST", "/people/1/reset"}} {
		ben.want(403, "Only admins", c[0], "/api/auth"+c[1], `{"admin":true}`)
	}

	// Tokens are personal.
	var tok struct{ Secret string }
	_ = json.Unmarshal([]byte(ben.want(201, "", "POST", "/api/auth/tokens", `{"name":"ben's agent"}`)), &tok)
	ana.want(200, "[]", "GET", "/api/auth/tokens", "")
	ana.want(404, "", "DELETE", "/api/auth/tokens/1", "")

	// Nobody can lock everyone out.
	ana.want(409, "own account", "DELETE", "/api/auth/people/1", "")
	ana.want(409, "own account", "PUT", "/api/auth/people/1", `{"admin":false}`)
	ana.want(204, "", "PUT", "/api/auth/people/2", `{"admin":true}`)
	ben.want(200, `"Ana"`, "GET", "/api/auth/people", "")
	ben.want(409, "MOCKER_PASSWORD", "POST", "/api/auth/people/1/reset", "")
	ben.want(204, "", "PUT", "/api/auth/name", `{"name":"Benjamin"}`)
	ben.want(422, "already has", "PUT", "/api/auth/name", `{"name":"ana"}`)

	// A reset link logs the person out everywhere.
	reset := invite(ana, "/api/auth/people/2/reset", `{}`)
	cat.want(204, "", "POST", "/api/auth/invite/accept", `{"code":"`+reset+`","password":"new password"}`)
	ben.want(401, "", "GET", "/api/projects", "")
	ben.want(204, "", "POST", "/api/auth/login", `{"name":"Benjamin","password":"new password"}`)

	// Removing a person ends their sessions and tokens. Their mocks stay.
	bearer := []string{"Authorization", "Bearer " + tok.Secret}
	cat.cookie = ""
	cat.want(200, "shop", "GET", "/api/projects", "", bearer...)
	ana.want(204, "", "DELETE", "/api/auth/people/2", "")
	cat.want(401, "", "GET", "/api/projects", "", bearer...)
	ben.want(401, "", "GET", "/api/projects", "")
	ana.want(200, "shop", "GET", "/api/projects", "")

	// An invite can be taken back.
	code = invite(ana, "/api/auth/invites", `{"admin":true}`)
	list := ana.want(200, `"admin":true`, "GET", "/api/auth/people", "")
	id := regexp.MustCompile(`"invites":\[\{"id":(\d+)`).FindStringSubmatch(list)
	if id == nil || strings.Contains(list, code) {
		t.Fatal(list)
	}
	ana.want(204, "", "DELETE", "/api/auth/invites/"+id[1], "")
	cat.want(404, "used", "POST", "/api/auth/invite/check", `{"code":"`+code+`"}`)
}

func TestSimultaneousEdits(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := &person{server: s}
	p.want(201, "", "POST", "/api/projects", `{"name":"p"}`)
	p.want(201, "", "POST", "/api/projects/1/endpoints", `{"method":"GET","path":"/a"}`)
	var e struct{ Responses []map[string]any }
	_ = json.Unmarshal([]byte(p.want(200, "rev", "GET", "/api/endpoints/1", "")), &e)
	first := e.Responses[0]
	save := func(status int, contains, name string, rev any) {
		t.Helper()
		first["name"], first["rev"] = name, rev
		b, _ := json.Marshal(first)
		p.want(status, contains, "PUT", "/api/responses/1", string(b))
	}
	rev := first["rev"]
	save(200, "mine", "mine", rev)
	save(409, "Someone else", "theirs", rev)
	save(200, "theirs", "theirs", "") // on purpose
}

func TestLoginLimitsGuesses(t *testing.T) {
	p := &person{server: startWith(t, filepath.Join(t.TempDir(), "m.db"), auth.Options{Password: "from the env"})}
	for range 10 {
		p.want(422, "Wrong", "POST", "/api/auth/login", `{"name":"admin","password":"guess"}`)
	}
	p.want(429, "five minutes", "POST", "/api/auth/login", `{"name":"Admin","password":"from the env"}`)
	p.want(422, "Wrong", "POST", "/api/auth/login", `{"name":"someone else","password":"guess"}`)
}

func TestLoginLimitIsPerVisitor(t *testing.T) {
	const guess, right = `{"name":"admin","password":"guess"}`, `{"name":"admin","password":"from the env"}`
	try := func(p *person, status int, body, from string) {
		t.Helper()
		p.want(status, "", "POST", "/api/auth/login", body, "X-Forwarded-For", from)
	}

	p := &person{server: startWith(t, filepath.Join(t.TempDir(), "a.db"), auth.Options{Password: "from the env", BehindProxy: true})}
	for i := range 10 {
		// The visitor can put anything in front of what the proxy adds.
		try(p, 422, guess, fmt.Sprintf("10.0.0.%d, 203.0.113.9", i))
	}
	try(p, 429, right, "203.0.113.9")
	try(p, 204, right, "198.51.100.7")
	for i := range 10 {
		try(p, 422, guess, fmt.Sprintf("2001:db8:1:2::%d", i))
	}
	try(p, 429, right, "2001:db8:1:2:ffff::1")
	try(p, 204, right, "2001:db8:1:3::1")

	// Without a proxy, the header is made up.
	p = &person{server: startWith(t, filepath.Join(t.TempDir(), "b.db"), auth.Options{Password: "from the env"})}
	for i := range 10 {
		try(p, 422, guess, fmt.Sprintf("203.0.113.%d", i))
	}
	try(p, 429, right, "198.51.100.7")
}

func TestPasswordFromEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	p := &person{server: startWith(t, path, auth.Options{Password: "first password"})}
	p.want(204, "", "POST", "/api/auth/login", `{"name":"admin","password":"first password"}`)
	p.want(409, "MOCKER_PASSWORD", "PUT", "/api/auth/password", `{"current":"first password","password":"other password"}`)

	// Same password: still logged in. New one: not.
	p.server = startWith(t, path, auth.Options{Password: "first password"})
	p.want(200, "", "GET", "/api/projects", "")
	p.server = startWith(t, path, auth.Options{Password: "second password"})
	p.want(401, "", "GET", "/api/projects", "")
	p.want(204, "", "POST", "/api/auth/login", `{"name":"admin","password":"second password"}`)
}

func TestNoLoginOnlyAnswersLocalhost(t *testing.T) {
	p := &person{server: start(t, filepath.Join(t.TempDir(), "m.db"))}
	p.want(200, `"off":true`, "GET", "/api/auth/status", "")
	p.want(200, "", "GET", "/api/projects", "")
	p.want(200, "", "GET", "/api/projects", "", "Host", "localhost:8080")
	p.want(403, "localhost", "GET", "/api/projects", "", "Host", "evil.test")
	p.want(403, "localhost", "POST", "/mcp", listTools, "Host", "evil.test")
}

// A mocked page must not get the admin's origin, and so its login.
func TestMockedPagesAreSandboxed(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	s.want("POST", "/_mocker/api/import", `{"mocker":1,"projects":[{"name":"p","endpoints":[
		{"method":"GET","path":"/html","responses":[{"contentType":"text/html","body":"<script></script>","headers":[{"name":"Content-Security-Policy","value":"default-src *"}]}]},
		{"method":"GET","path":"/none","responses":[{"contentType":"","body":"<script></script>"}]},
		{"method":"GET","path":"/json","responses":[{}]}]}]}`, 201, "p")
	for path, want := range map[string]bool{"/p/html": true, "/p/none": true, "/p/json": false} {
		csp := strings.Join(s.fetch("GET", path, nil).Header.Values("Content-Security-Policy"), "; ")
		if strings.Contains(csp, "sandbox") != want || strings.Contains(csp, "allow-same-origin") {
			t.Errorf("%s: %q", path, csp)
		}
	}
	if csp := s.fetch("GET", "/_mocker/", nil).Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("admin: %q", csp)
	}
}

func TestParse(t *testing.T) {
	for _, k := range []string{"ADDR", "MOCKER_DATA", "MOCKER_PASSWORD", "MOCKER_NO_LOGIN", "MOCKER_USER", "MOCKER_URL", "XDG_DATA_HOME"} {
		t.Setenv(k, "")
	}
	t.Chdir(t.TempDir())
	cfg, err := parse(nil)
	if err != nil || cfg.addr != "127.0.0.1:8080" || cfg.auth.Off || !filepath.IsAbs(cfg.data) {
		t.Errorf("%+v %v", cfg, err)
	}
	if err := os.MkdirAll("data", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("data/mocker.db", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := parse(nil); cfg.data != "data" {
		t.Errorf("existing ./data is ignored: %q", cfg.data)
	}
	t.Setenv("ADDR", ":1")
	if cfg, err := parse([]string{"--addr", ":2", "--data=x", "--no-login"}); err != nil || cfg.addr != ":2" || cfg.data != "x" || !cfg.auth.Off {
		t.Errorf("%+v %v", cfg, err)
	}
	if cfg, err := parse([]string{"reset-password", "ana", "--data", "y"}); err != nil || cfg.name != "ana" || cfg.command != "reset-password" || cfg.data != "y" {
		t.Errorf("%+v %v", cfg, err)
	}
	for _, args := range [][]string{{"nope"}, {"--nope"}, {"version", "extra"}} {
		if _, err := parse(args); err == nil {
			t.Errorf("%v was accepted", args)
		}
	}
	if cfg, err := parse([]string{"--url", "https://mocks.example.com/"}); err != nil || cfg.url != "https://mocks.example.com" {
		t.Errorf("%+v %v", cfg, err)
	}
	for _, u := range []string{"mocks.example.com", "ftp://x", "https://", "https://x.com/mocks", "https://x.com/?a"} {
		if _, err := parse([]string{"--url", u}); err == nil {
			t.Errorf("%q was accepted", u)
		}
	}
	if !regexp.MustCompile(`--addr +ADDR`).MatchString(usage) {
		t.Error("usage")
	}
}
