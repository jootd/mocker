package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

type cond = map[string]string

func when(name string, conditions ...cond) string {
	b, _ := json.Marshal(map[string]any{"name": name, "matchMode": "any", "conditions": conditions, "status": 200, "contentType": "text/plain", "body": name})
	return string(b)
}

func TestConditions(t *testing.T) {
	tests := []struct {
		name    string
		c       cond
		path    string
		headers map[string]string
		want    bool
	}{
		{"query equals", cond{"source": "query", "name": "page", "op": "equals", "value": "2"}, "/a/7?page=2", nil, true},
		{"query differs", cond{"source": "query", "name": "page", "op": "equals", "value": "2"}, "/a/7?page=1", nil, false},
		{"query missing", cond{"source": "query", "name": "page", "op": "equals", "value": ""}, "/a/7", nil, false},
		{"query empty value", cond{"source": "query", "name": "page", "op": "equals", "value": ""}, "/a/7?page=", nil, true},
		{"query repeated", cond{"source": "query", "name": "tag", "op": "equals", "value": "b"}, "/a/7?tag=a&tag=b", nil, true},
		{"query decoded", cond{"source": "query", "name": "q", "op": "equals", "value": "a b&c"}, "/a/7?q=a+b%26c", nil, true},
		{"query contains", cond{"source": "query", "name": "q", "op": "contains", "value": "ell"}, "/a/7?q=hello", nil, true},
		{"header any case", cond{"source": "header", "name": "x-tenant", "op": "equals", "value": "acme"}, "/a/7", map[string]string{"X-Tenant": "acme"}, true},
		{"header absent", cond{"source": "header", "name": "Authorization", "op": "absent"}, "/a/7", nil, true},
		{"header not absent", cond{"source": "header", "name": "Authorization", "op": "absent"}, "/a/7", map[string]string{"Authorization": "x"}, false},
		{"header present", cond{"source": "header", "name": "Authorization", "op": "present"}, "/a/7", map[string]string{"Authorization": "x"}, true},
		{"host", cond{"source": "header", "name": "Host", "op": "contains", "value": "127.0.0.1"}, "/a/7", nil, true},
		{"path equals", cond{"source": "path", "name": "id", "op": "equals", "value": "7"}, "/a/7", nil, true},
		{"path regex", cond{"source": "path", "name": "id", "op": "regex", "value": `^\d+$`}, "/a/abc", nil, false},
	}
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := s.api("POST", "/projects", `{"name":"p"}`, 201)
	e := s.api("POST", fmt.Sprintf("/projects/%d/endpoints", p), `{"method":"GET","path":"/a/{id}"}`, 201)
	r := s.api("POST", fmt.Sprintf("/endpoints/%d/responses", e), when("first", cond{"source": "query", "name": "x", "op": "present"}), 201)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := server{t, s.Server}
			s.api("PUT", fmt.Sprintf("/responses/%d", r), when("hit", tt.c), 200)
			s.fetch("GET", "/p"+tt.path, tt.headers)
			if got := s.log(p)[0].Response == "hit"; got != tt.want {
				t.Errorf("matched %v, want %v: %+v", got, tt.want, s.entry(s.log(p)[0].ID).Checks)
			}
		})
	}
}

func TestBodyConditions(t *testing.T) {
	const js = `{"currency":"XXX","amount":25.0,"ok":true,"none":null,"user":{"email":"a@b.c"},"tags":["a","b"],"empty":[],"items":[{"sku":"s1"}]}`
	field := func(name, op, value string) cond {
		return cond{"source": "body", "name": name, "op": op, "value": value}
	}
	tests := []struct {
		c      cond
		body   string
		reason string // empty means it matches
	}{
		{field("currency", "equals", "XXX"), js, ""},
		{field("currency", "equals", "EUR"), js, `Body field currency is "XXX", expected "EUR".`},
		{field("amount", "equals", "25"), js, ""},
		{field("amount", "equals", "26"), js, `Body field amount is "25.0", expected "26".`},
		{field("ok", "equals", "true"), js, ""},
		{field("none", "present", ""), js, ""},
		{field("user.email", "regex", "@b"), js, ""},
		{field("items.0.sku", "equals", "s1"), js, ""},
		{field("tags", "equals", "b"), js, ""},
		{field("tags", "equals", "c"), js, `Body field tags is "a, b", expected "c".`},
		{field("empty", "present", ""), js, ""},
		{field("nope", "absent", ""), js, ""},
		{field("currency", "absent", ""), js, "Body field currency is present, expected none."},
		{field("user.name", "present", ""), js, "Body field user.name is missing."},
		{field("a", "present", ""), "", "Body field a is missing: the request has no body."},
		{field("a", "present", ""), "hello", "Body field a is missing: the body is not JSON or a form."},
	}
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := s.api("POST", "/projects", `{"name":"p"}`, 201)
	e := s.api("POST", fmt.Sprintf("/projects/%d/endpoints", p), `{"method":"POST","path":"/a"}`, 201)
	r := s.api("POST", fmt.Sprintf("/endpoints/%d/responses", e), when("first", cond{"source": "query", "name": "x", "op": "present"}), 201)
	for _, tt := range tests {
		s.api("PUT", fmt.Sprintf("/responses/%d", r), when("hit", tt.c), 200)
		resp, err := http.Post(s.URL+"/p/a", "application/json", strings.NewReader(tt.body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := s.entry(s.log(p)[0].ID).Checks[0].Reason; got != tt.reason {
			t.Errorf("%v: got %q, want %q", tt.c, got, tt.reason)
		}
	}

	s.api("PUT", fmt.Sprintf("/responses/%d", r), when("hit", field("plan", "equals", "a b")), 200)
	resp, err := http.PostForm(s.URL+"/p/a", url.Values{"plan": {"a b"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := s.log(p)[0].Response; got != "hit" {
		t.Errorf("form field: answered by %q", got)
	}
	s.api("PUT", fmt.Sprintf("/responses/%d", r), when("hit", field("a..b", "present", "")), 422)
}

func TestConditionsCombineAndProtect(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := s.api("POST", "/projects", `{"name":"p"}`, 201)
	eps := fmt.Sprintf("/projects/%d/endpoints", p)
	e := s.api("POST", eps, `{"method":"GET","path":"/a/{id}"}`, 201)
	add := fmt.Sprintf("/endpoints/%d/responses", e)

	// Any body plus conditions is not a catch-all: it goes above the default.
	page := cond{"source": "query", "name": "page", "op": "equals", "value": "2"}
	s.api("POST", add, when("both", page, cond{"source": "path", "name": "id", "op": "equals", "value": "7"}), 201)
	s.want("GET", "/p/a/7?page=2", "", 200, "both")
	s.want("GET", "/p/a/8?page=2", "", 200, "{}")
	s.want("GET", "/p/a/7", "", 200, "{}")

	// The path parameter is in use.
	s.api("PUT", fmt.Sprintf("/endpoints/%d", e), `{"method":"GET","path":"/a/{other}"}`, 422)
	s.api("PUT", fmt.Sprintf("/endpoints/%d", e), `{"method":"GET","path":"/b/{id}"}`, 200)

	// The failure reason must not leak a masked header.
	s.api("POST", add, when("auth", cond{"source": "header", "name": "authorization", "op": "equals", "value": "Bearer right"}), 201)
	s.fetch("GET", "/p/b/7", map[string]string{"Authorization": "Bearer s3cret"})
	if b, _ := json.Marshal(s.entry(s.log(p)[0].ID)); strings.Contains(string(b), "s3cret") {
		t.Errorf("leaked: %s", b)
	}

	for _, bad := range []cond{
		{"source": "query", "name": "", "op": "equals"},
		{"source": "header", "name": "a b", "op": "present"},
		{"source": "path", "name": "nope", "op": "equals"},
		{"source": "query", "name": "q", "op": "regex", "value": "("},
		{"source": "query", "name": "q", "op": "contains", "value": ""},
		{"source": "query", "name": "q", "op": "like", "value": "x"},
		{"source": "cookie", "name": "q", "op": "equals", "value": "x"},
	} {
		s.api("POST", add, when("bad", bad), 422)
	}
	s.api("POST", eps, `{"method":"GET","path":"/{id}/{id}"}`, 422)

	// One click on a logged GET matches its query.
	s.want("GET", "/p/list?page=3&tag=a&tag=b", "", 404, "endpoint_not_found")
	s.mock(s.log(p)[0].ID, `{}`, 201)
	s.want("GET", "/p/list?tag=b&tag=a&page=3", "", 200, "{}")
	if got := s.log(p)[0].Response; got != "From request log" {
		t.Errorf("answered by %q", got)
	}
	s.want("GET", "/p/list?page=4", "", 200, "{}")
	if got := s.log(p)[0].Response; got != "Default" {
		t.Errorf("answered by %q", got)
	}
}
