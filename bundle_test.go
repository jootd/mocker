package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestTemplatedResponse(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := s.api("POST", "/projects", `{"name":"p"}`, 201)
	e := s.api("POST", fmt.Sprintf("/projects/%d/endpoints", p), `{"method":"POST","path":"/users/{id}"}`, 201)
	add := fmt.Sprintf("/endpoints/%d/responses", e)
	r := s.api("POST", add, `{"matchMode":"contains","matchBody":"{\"email\":\"x\"}","status":201,"contentType":"application/json","template":true,
		"body":"{\"id\":{{path.id}},\"email\":\"{{body.email}}\"}","headers":[{"name":"Location","value":"/users/{{path.id}}"}]}`, 201)
	resp, body := s.do("POST", "/p/users/7", `{"email":"x"}`)
	if body != `{"id":7,"email":"x"}` || resp.Header.Get("Location") != "/users/7" {
		t.Errorf("%s %v", body, resp.Header)
	}
	s.api("PUT", fmt.Sprintf("/endpoints/%d", e), `{"method":"POST","path":"/users/{uid}"}`, 422)
	for _, bad := range []string{`{\"id\":{{path.nope}}}`, `{\"id\":{{what}}}`, `{\"id\" {{path.id}}}`} {
		s.api("PUT", fmt.Sprintf("/responses/%d", r), `{"matchMode":"any","status":200,"contentType":"application/json","template":true,"body":"`+bad+`"}`, 422)
	}
	// Switched off, braces are sent as written.
	s.api("PUT", fmt.Sprintf("/responses/%d", r), `{"matchMode":"any","status":200,"contentType":"text/plain","body":"{{what}}"}`, 200)
	s.want("POST", "/p/users/7", "", 200, "{{what}}")
}

func TestExportImport(t *testing.T) {
	src := start(t, filepath.Join(t.TempDir(), "m.db"))
	p := src.api("POST", "/projects", `{"name":"shop","cors":true}`, 201)
	e := src.api("POST", fmt.Sprintf("/projects/%d/endpoints", p), `{"method":"GET","path":"/a/{id}"}`, 201)
	src.api("POST", fmt.Sprintf("/endpoints/%d/responses", e), when("vip <&>", cond{"source": "query", "name": "vip", "op": "present"}), 201)
	resp, file := src.do("GET", fmt.Sprintf("/_mocker/api/projects/%d/export", p), "")
	if d := resp.Header.Get("Content-Disposition"); d != `attachment; filename="shop.mocker.json"` || !strings.Contains(file, "vip <&>") {
		t.Fatalf("%s %s", d, file)
	}

	dst := start(t, filepath.Join(t.TempDir(), "m.db"))
	dst.api("POST", "/import", file, 201)
	dst.want("GET", "/shop/a/1?vip=1", "", 200, "vip <&>")
	dst.want("GET", "/shop/a/1", "", 200, "{}")
	if _, again := dst.do("GET", "/_mocker/api/export", ""); again != file {
		t.Errorf("round trip changed the file:\n%s\n%s", file, again)
	}

	// A taken name asks first, then replaces in place or adds a copy.
	dst.api("POST", "/projects/1/endpoints", `{"method":"GET","path":"/extra"}`, 201)
	dst.want("POST", "/_mocker/api/import", file, 409, "shop already exists.")
	dst.want("GET", "/shop/extra", "", 200, "{}")
	dst.want("POST", "/_mocker/api/import?existing=copy", file, 201, `"name":"shop-2"`)
	dst.want("GET", "/shop-2/a/1?vip=1", "", 200, "vip")
	dst.want("POST", "/_mocker/api/import?existing=replace", file, 201, `"id":1,"name":"shop"`)
	dst.want("GET", "/shop/extra", "", 404, "endpoint_not_found")
	dst.want("GET", "/shop/a/1", "", 200, "{}")

	// Short, hand-written files work.
	dst.api("POST", "/import", `{"mocker":1,"projects":[{"name":"mini","endpoints":[{"method":"get","path":"u/{id}","responses":[{"body":"{\"id\":{{path.id}}}"}]}]}]}`, 201)
	dst.want("GET", "/mini/u/5", "", 200, `{"id":5}`)

	for _, bad := range []struct{ file, message string }{
		{`[]`, "neither"},
		{`{"openapi":"3.0.0","paths":{}}`, "no endpoints"},
		{`openapi: [`, "can't be read"},
		{`{"projects":[]}`, "isn't a Mocker export"},
		{`{"mocker":2}`, "newer"},
		{`{"mocker":1,"projects":[{"name":"ok1"},{"name":"a b"}]}`, "a b"},
		{`{"mocker":1,"projects":[{"name":"ok1"},{"name":"ok1"}]}`, "already exists"},
		{`{"mocker":1,"projects":[{"name":"ok1","endpoints":[{"method":"GET","path":"/x/{a}"},{"method":"GET","path":"/x/{b}"}]}]}`, "already exists"},
		{`{"mocker":1,"projects":[{"name":"ok1","endpoints":[{"method":"GET","path":"/x","responses":[{"status":99}]}]}]}`, "ok1: GET /x, response 1, status"},
	} {
		dst.want("POST", "/_mocker/api/import", bad.file, 400, bad.message)
	}
	dst.want("GET", "/ok1/x", "", 404, "project_not_found") // nothing half-imported
}
