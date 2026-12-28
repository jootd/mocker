package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jootd/mocker/auth"
	"github.com/jootd/mocker/database"
)

type server struct {
	t *testing.T
	*httptest.Server
}

func start(t *testing.T, dbPath string) server {
	t.Helper()
	return startWith(t, dbPath, auth.Options{Off: true})
}

func startWith(t *testing.T, dbPath string, options auth.Options) server {
	t.Helper()
	db, err := database.Open(context.Background(), dbPath)
	if err != nil {
		t.Fatal(err)
	}
	guard, err := auth.New(context.Background(), db, options)
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHandler(context.Background(), db, guard, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return serve(t, h)
}

func serve(t *testing.T, h http.Handler) server {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return server{t, s}
}

func (s server) do(method, path, body string) (*http.Response, string) {
	s.t.Helper()
	req, err := http.NewRequest(method, s.URL+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, string(b)
}

func (s server) want(method, path, body string, status int, contains string) {
	s.t.Helper()
	resp, got := s.do(method, path, body)
	if resp.StatusCode != status || !strings.Contains(got, contains) {
		s.t.Errorf("%s %s %s: got %d %s, want %d containing %q", method, path, body, resp.StatusCode, got, status, contains)
	}
}

// api calls the admin API and returns the id in the answer, if any.
func (s server) api(method, path, body string, status int) int {
	s.t.Helper()
	resp, got := s.do(method, "/_mocker/api"+path, body)
	if resp.StatusCode != status {
		s.t.Fatalf("%s %s: got %d %s, want %d", method, path, resp.StatusCode, got, status)
	}
	var out struct{ ID int }
	_ = json.Unmarshal([]byte(got), &out)
	return out.ID
}

func reply(mode, match, body string) string {
	b, _ := json.Marshal(map[string]any{"name": body, "matchMode": mode, "matchBody": match, "status": 200, "contentType": "text/plain", "body": body})
	return string(b)
}

func TestMocksGoLiveAndDisappear(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "nested", "m.db"))
	p := s.api("POST", "/projects", `{"name":"shop"}`, 201)
	e := s.api("POST", fmt.Sprintf("/projects/%d/endpoints", p), `{"method":"GET","path":"items"}`, 201)

	s.want("GET", "/shop/items", "", 200, "{}")
	s.want("HEAD", "/shop/items", "", 200, "")
	s.want("POST", "/shop/items", "", 404, "mocked for GET, not POST")
	s.want("GET", "/shop/nope", "", 404, "endpoint_not_found")
	s.want("GET", "/other/items", "", 404, "project_not_found")

	s.api("PUT", fmt.Sprintf("/projects/%d", p), `{"name":"store"}`, 200)
	s.want("GET", "/shop/items", "", 404, "project_not_found")
	s.want("GET", "/store/items", "", 200, "{}")

	s.api("DELETE", fmt.Sprintf("/endpoints/%d", e), "", 204)
	s.want("GET", "/store/items", "", 404, "endpoint_not_found")
	s.api("GET", fmt.Sprintf("/endpoints/%d", e), "", 404)
}

func TestResponseOrder(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := s.api("POST", "/projects", `{"name":"shop"}`, 201)
	e := s.api("POST", fmt.Sprintf("/projects/%d/endpoints", p), `{"method":"POST","path":"/orders"}`, 201)
	add := fmt.Sprintf("/endpoints/%d/responses", e)

	// Rules added later still land above the default catch-all.
	a := s.api("POST", add, reply("contains", `{"sku":"a"}`, "A"), 201)
	b := s.api("POST", add, reply("contains", `{"vip":true}`, "VIP"), 201)
	s.want("POST", "/shop/orders", `{"sku":"a"}`, 200, "A")
	s.want("POST", "/shop/orders", `{"vip":true}`, 200, "VIP")
	s.want("POST", "/shop/orders", `{"sku":"z"}`, 200, "{}")
	s.want("POST", "/shop/orders", `{"sku":"a","vip":true}`, 200, "A")

	_, body := s.do("GET", fmt.Sprintf("/_mocker/api/endpoints/%d", e), "")
	var got struct{ Responses []struct{ ID int } }
	if err := json.Unmarshal([]byte(body), &got); err != nil || len(got.Responses) != 3 {
		t.Fatalf("%v %s", err, body)
	}
	def := got.Responses[2].ID

	s.api("PUT", add+"/order", fmt.Sprintf(`{"ids":[%d,%d,%d]}`, b, a, def), 204)
	s.want("POST", "/shop/orders", `{"sku":"a","vip":true}`, 200, "VIP")
	s.api("PUT", add+"/order", fmt.Sprintf(`{"ids":[%d,%d]}`, b, a), 400)

	s.api("DELETE", fmt.Sprintf("/responses/%d", def), "", 204)
	s.want("POST", "/shop/orders", `{}`, 404, "no_response_matched")

	c := s.api("POST", fmt.Sprintf("/responses/%d/duplicate", b), "", 201)
	s.api("PUT", fmt.Sprintf("/responses/%d", c), reply("exact", `{}`, "EMPTY"), 200)
	s.want("POST", "/shop/orders", `{}`, 200, "EMPTY")
}

func TestPathParams(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := s.api("POST", "/projects", `{"name":"u"}`, 201)
	eps := fmt.Sprintf("/projects/%d/endpoints", p)
	for _, path := range []string{"/users/{id}", "/users/me", "/{kind}/me/x", "/users/{id}/x"} {
		e := s.api("POST", eps, fmt.Sprintf(`{"method":"GET","path":%q}`, path), 201)
		s.api("POST", fmt.Sprintf("/endpoints/%d/responses", e), reply("exact", "", "["+path+"]"), 201)
	}
	s.want("GET", "/u/users/42", "", 200, "[/users/{id}]")
	s.want("GET", "/u/users/me", "", 200, "[/users/me]")
	s.want("GET", "/u/users/me/x", "", 200, "[/users/{id}/x]")
	s.want("GET", "/u/users/", "", 404, "endpoint_not_found")
	s.want("GET", "/u/users/1/2/3", "", 404, "endpoint_not_found")

	s.api("POST", eps, `{"method":"GET","path":"/users/{uid}"}`, 422)
	s.api("POST", eps, `{"method":"GET","path":"/users/a{id}"}`, 422)
	s.api("POST", eps, `{"method":"GET","path":"/users?x=1"}`, 422)
}

func TestStatusHeadersAndDelay(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := s.api("POST", "/projects", `{"name":"d"}`, 201)
	e := s.api("POST", fmt.Sprintf("/projects/%d/endpoints", p), `{"method":"DELETE","path":"/x"}`, 201)
	add := fmt.Sprintf("/endpoints/%d/responses", e)
	s.api("POST", add, `{"matchMode":"exact","matchBody":"slow","status":503,"contentType":"application/problem+json","body":"[1]","delayMs":150,
		"headers":[{"name":"Set-Cookie","value":"a=1"},{"name":"Set-Cookie","value":"b=2"}]}`, 201)

	begin := time.Now()
	resp, body := s.do("DELETE", "/d/x", "slow")
	if resp.StatusCode != 503 || body != "[1]" || len(resp.Header.Values("Set-Cookie")) != 2 ||
		resp.Header.Get("Content-Type") != "application/problem+json" {
		t.Errorf("got %d %s %v", resp.StatusCode, body, resp.Header)
	}
	if d := time.Since(begin); d < 150*time.Millisecond {
		t.Errorf("answered after %v, want at least 150ms", d)
	}

	s.api("POST", add, `{"matchMode":"any","status":200,"contentType":"application/x-ndjson","body":"{}\n{}"}`, 201)
	for _, bad := range []string{
		`{"matchMode":"any","status":200,"contentType":"application/hal+json; charset=utf-8","body":"{}\n{}"}`,
		`{"matchMode":"any","status":101}`,
		`{"matchMode":"nope","status":200}`,
		`{"matchMode":"contains","matchBody":"{","status":200}`,
		`{"matchMode":"schema","matchBody":"{\"type\":\"wat\"}","status":200}`,
		`{"matchMode":"any","status":200,"contentType":"application/json","body":"{"}`,
		`{"matchMode":"any","status":200,"headers":[{"name":"a b","value":""}]}`,
		`{"matchMode":"any","status":200,"headers":[{"name":"X","value":"a\r\nY: b"}]}`,
	} {
		s.api("POST", add, bad, 422)
	}
}

func TestDelayStopsWhenClientLeaves(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.MustExec(`INSERT INTO project (id, name) VALUES (1, 'p');
		INSERT INTO endpoint (id, project_id, method, path) VALUES (1, 1, 'GET', '/slow');
		INSERT INTO response (endpoint_id, position, name, delay_ms) VALUES (1, 0, 'late', 30000);`)
	guard, err := auth.New(context.Background(), db, auth.Options{Off: true})
	if err != nil {
		t.Fatal(err)
	}
	h, err := newHandler(context.Background(), db, guard, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/p/slow", nil).WithContext(ctx))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting after the client left")
	}
}

func TestAdminRoutes(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	if resp, _ := s.do("GET", "/", ""); resp.StatusCode != 302 || resp.Header.Get("Location") != "/_mocker/" {
		t.Errorf("root: %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	s.api("GET", "/nope", "", 404)
	for _, name := range []string{"_mocker", "a/b", "a b", ""} {
		s.api("POST", "/projects", fmt.Sprintf(`{"name":%q}`, name), 422)
	}
	s.api("POST", "/projects", `{"name":"twice"}`, 201)
	s.api("POST", "/projects", `{"name":"twice"}`, 422)

	resp, err := http.Post(s.URL+"/_mocker/api/projects", "text/plain", strings.NewReader(`{"name":"csrf"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 415 {
		t.Errorf("form-style post: got %d, want 415", resp.StatusCode)
	}
}
