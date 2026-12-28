package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jootd/mocker/reqlog"
)

func (s server) log(project int) []reqlog.Summary {
	s.t.Helper()
	_, body := s.do("GET", fmt.Sprintf("/_mocker/api/projects/%d/log", project), "")
	var out []reqlog.Summary
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		s.t.Fatal(err, body)
	}
	return out
}

func (s server) entry(id int64) reqlog.Entry {
	s.t.Helper()
	_, body := s.do("GET", fmt.Sprintf("/_mocker/api/log/%d", id), "")
	var out reqlog.Entry
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		s.t.Fatal(err, body)
	}
	return out
}

func (s server) mock(id int64, body string, status int) (endpoint, response int) {
	s.t.Helper()
	resp, got := s.do("POST", fmt.Sprintf("/_mocker/api/log/%d/mock", id), body)
	if resp.StatusCode != status {
		s.t.Fatalf("mock from log: got %d %s, want %d", resp.StatusCode, got, status)
	}
	var out struct{ EndpointID, ResponseID int }
	_ = json.Unmarshal([]byte(got), &out)
	return out.EndpointID, out.ResponseID
}

func TestRequestLogAndMockFromIt(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := s.api("POST", "/projects", `{"name":"shop"}`, 201)
	other := s.api("POST", "/projects", `{"name":"other"}`, 201)

	const order = `{"sku":"a","n":9007199254740993}`
	s.want("POST", "/shop/orders/42?x=1", order, 404, "endpoint_not_found")
	l := s.log(p)
	if len(l) != 1 || l[0].Path != "/shop/orders/42" || l[0].MockPath != "/orders/42" || l[0].Query != "x=1" || l[0].Outcome != "endpoint_not_found" || l[0].Status != 404 {
		t.Fatalf("%+v", l)
	}
	if n := len(s.log(other)); n != 0 {
		t.Errorf("other project sees %d entries", n)
	}

	// The unknown endpoint becomes a mock that knows this body and any other.
	e, r := s.mock(l[0].ID, `{"path":"/orders/{id}"}`, 201)
	s.mock(l[0].ID, `{"path":"/orders/{id}"}`, 422) // already there
	s.api("PUT", fmt.Sprintf("/responses/%d", r), reply("exact", order, "KNOWN"), 200)
	s.want("POST", "/shop/orders/7", order, 200, "KNOWN")
	s.want("POST", "/shop/orders/7", `{"sku":"b","n":9007199254740993}`, 200, "{}")

	got := s.entry(s.log(p)[0].ID)
	if got.Outcome != "matched" || got.Response != "Default" || len(got.Checks) != 2 || got.Checks[0].Reason != `sku is "b", expected "a".` || !got.Checks[1].Matched {
		t.Errorf("%+v", got)
	}

	// On an existing endpoint only a response is added.
	e2, r2 := s.mock(got.ID, `{}`, 201)
	if e2 != e || r2 == r {
		t.Errorf("got endpoint %d response %d", e2, r2)
	}
	s.want("GET", "/shop/plain", "", 404, "endpoint_not_found")
	s.mock(s.log(p)[0].ID, `{}`, 201)
	s.want("GET", "/shop/plain", "", 200, "{}")
	s.mock(s.log(p)[0].ID, `{}`, 400) // endpoint exists, nothing to match on

	s.want("GET", "/shpo/plain", "", 404, "project_not_found")
	if l := s.log(other); len(l) != 1 || l[0].ProjectID != 0 {
		t.Errorf("a call to no project should show everywhere: %+v", l)
	}
	s.mock(s.log(p)[0].ID, `{}`, 400)

	s.api("DELETE", fmt.Sprintf("/projects/%d/log", p), "", 204)
	if n := len(s.log(p)); n != 0 {
		t.Errorf("%d entries after clearing", n)
	}
}

func TestLogMasksCredentialsAndIsBounded(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := s.api("POST", "/projects", `{"name":"shop"}`, 201)
	s.fetch("GET", "/shop/x", map[string]string{"Authorization": "Bearer s3cret", "Cookie": "sid=s3cret"})
	got := s.entry(s.log(p)[0].ID)
	if b, _ := json.Marshal(got); strings.Contains(string(b), "s3cret") || !strings.Contains(string(b), "Bearer ••••") {
		t.Errorf("%s", b)
	}
	s.do("POST", "/shop/x", strings.Repeat("é", 70_000))
	if got := s.entry(s.log(p)[0].ID); !got.Truncated || len(got.Body) > 64<<10 {
		t.Errorf("truncated %v, %d bytes", got.Truncated, len(got.Body))
	}
	s.mock(s.log(p)[0].ID, `{"path":"/x"}`, 201)
	for range 310 {
		s.do("GET", "/shop/y", "")
	}
	if n := len(s.log(p)); n != 300 {
		t.Errorf("%d entries, want 300", n)
	}
}

func (s server) fetch(method, path string, headers map[string]string) *http.Response {
	s.t.Helper()
	req, _ := http.NewRequest(method, s.URL+path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		s.t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

func TestCORS(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := s.api("POST", "/projects", `{"name":"shop"}`, 201)
	eps := fmt.Sprintf("/projects/%d/endpoints", p)
	e := s.api("POST", eps, `{"method":"PUT","path":"/a"}`, 201)
	origin := map[string]string{"Origin": "http://app.test"}
	preflight := map[string]string{"Origin": "http://app.test", "Access-Control-Request-Method": "PUT", "Access-Control-Request-Headers": "x-a,authorization"}
	const acao = "Access-Control-Allow-Origin"

	if r := s.fetch("PUT", "/shop/a", origin); r.Header.Get(acao) != "" {
		t.Error("CORS headers while off")
	}
	if r := s.fetch("OPTIONS", "/shop/a", preflight); r.StatusCode != 404 {
		t.Errorf("preflight while off: %d", r.StatusCode)
	}

	s.api("PUT", fmt.Sprintf("/projects/%d", p), `{"name":"shop","cors":true}`, 200)
	r := s.fetch("OPTIONS", "/shop/a", preflight)
	if r.StatusCode != 204 || r.Header.Get(acao) != "http://app.test" || r.Header.Get("Access-Control-Allow-Methods") != "PUT" || r.Header.Get("Access-Control-Allow-Headers") != "x-a,authorization" {
		t.Errorf("preflight: %d %v", r.StatusCode, r.Header)
	}
	if r := s.fetch("GET", "/shop/none", origin); r.StatusCode != 404 || r.Header.Get(acao) == "" {
		t.Errorf("errors must be readable too: %d %v", r.StatusCode, r.Header)
	}

	// Hand-written CORS headers win and are not duplicated.
	s.api("POST", fmt.Sprintf("/endpoints/%d/responses", e), `{"matchMode":"exact","matchBody":"","status":200,
		"headers":[{"name":"access-control-allow-origin","value":"https://only.test"},{"name":"X-Total","value":"3"}]}`, 201)
	r = s.fetch("PUT", "/shop/a", origin)
	if v := r.Header.Values(acao); len(v) != 1 || v[0] != "https://only.test" || r.Header.Get("Access-Control-Expose-Headers") != "X-Total" {
		t.Errorf("%v", r.Header)
	}

	// So does an OPTIONS endpoint of your own.
	s.api("POST", eps, `{"method":"OPTIONS","path":"/a"}`, 201)
	if r := s.fetch("OPTIONS", "/shop/a", preflight); r.StatusCode != 200 {
		t.Errorf("own OPTIONS mock: %d", r.StatusCode)
	}
}
