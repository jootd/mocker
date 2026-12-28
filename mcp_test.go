package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type agent struct {
	t *testing.T
	*mcp.ClientSession
}

func (a agent) call(name string, args map[string]any) (string, bool) {
	a.t.Helper()
	res, err := a.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		a.t.Fatalf("%s: %v", name, err)
	}
	return res.Content[0].(*mcp.TextContent).Text, !res.IsError
}

func (a agent) ok(name string, args map[string]any, contains ...string) string {
	a.t.Helper()
	text, ok := a.call(name, args)
	for _, c := range contains {
		if !ok || !strings.Contains(text, c) {
			a.t.Errorf("%s: want %q in:\n%s", name, c, text)
		}
	}
	return text
}

func (a agent) fails(name string, args map[string]any, contains string) {
	a.t.Helper()
	if text, ok := a.call(name, args); ok || !strings.Contains(text, contains) {
		a.t.Errorf("%s: want an error with %q, got:\n%s", name, contains, text)
	}
}

type m = map[string]any

func TestMCP(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: s.URL + "/_mocker/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	a := agent{t, session}

	tools, err := session.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 11 {
		t.Fatalf("%v %+v", err, tools)
	}
	a.fails("list_requests", m{"project": "shop"}, "no projects yet")

	// Bodies may be JSON values. The project appears on its own.
	user := m{"project": "shop", "method": "GET", "path": "/users/{id}", "responses": []m{
		{"name": "No login", "status": 401, "conditions": []m{{"source": "header", "name": "Authorization", "op": "absent"}}, "body": m{"error": "login"}},
		{"name": "User", "body": `{"id": {{path.id}}}`},
	}}
	a.ok("put_endpoint", user, s.URL+"/shop/users/{id}", `"name": "User"`)
	s.want("GET", "/shop/users/7", "", 401, `"error": "login"`)
	if r := s.fetch("GET", "/shop/users/7", map[string]string{"Authorization": "x"}); r.StatusCode != 200 {
		t.Errorf("status %d", r.StatusCode)
	}

	// What get returns can be put back unchanged.
	var got m
	if err := json.Unmarshal([]byte(a.ok("get_endpoint", m{"project": "shop", "method": "get", "path": "/users/{x}"})), &got); err != nil {
		t.Fatal(err)
	}
	a.ok("put_endpoint", m{"project": "shop", "method": "GET", "path": got["path"], "responses": got["responses"]}, "No login")
	a.ok("list_mocks", m{"project": "shop"}, `"endpointCount": 1`, "401 No login: header Authorization absent", "200 User: any request")
	a.ok("list_mocks", nil, `"name": "shop"`)

	// The debugging loop: find the unanswered call and the reason.
	a.ok("clear_requests", m{"project": "shop"})
	a.ok("put_endpoint", m{"project": "shop", "method": "POST", "path": "/pay", "responses": []m{{"matchMode": "contains", "matchBody": m{"amount": 5}}}}, `"responses"`)
	s.want("POST", "/shop/pay", `{"amount":6}`, 404, "no_response_matched")
	s.want("POST", "/shop/pay", `{"amount":5}`, 200, "{}")
	var list struct{ Requests []struct{ ID int64 } }
	_ = json.Unmarshal([]byte(a.ok("list_requests", m{"project": "shop", "unanswered_only": true}, `"path": "/shop/pay"`, "amount is 6, expected 5.")), &list)
	if len(list.Requests) != 1 {
		t.Fatalf("%+v", list)
	}
	a.ok("get_request", m{"id": list.Requests[0].ID}, "amount is 6, expected 5.", `"rulesChecked"`, `"amount": 6`)

	a.ok("put_endpoint", m{"project": "shop", "method": "GET", "path": "/w", "responses": []m{{}, {"status": 500}}}, "never sent")
	// One response at a time: the rest, and fields left out, stay as they are.
	one := func(resp m, more m) m {
		args := m{"project": "shop", "method": "GET", "path": "/users/{id}", "response": resp}
		for k, v := range more {
			args[k] = v
		}
		return args
	}
	a.ok("put_response", one(m{"name": "No login", "status": 403}, nil), "changed No login", "403 No login: header Authorization absent")
	s.want("GET", "/shop/users/7", "", 403, `"error": "login"`)
	a.ok("put_response", one(m{"name": "Zero", "status": 410, "conditions": []m{{"source": "path", "name": "id", "op": "equals", "value": "0"}}}, m{"position": 1}), "added Zero")
	s.want("GET", "/shop/users/0", "", 410, "{}")
	if text := a.ok("list_mocks", m{"project": "shop", "search": "users"}); strings.Index(text, "Zero") > strings.Index(text, "No login") || !strings.Contains(text, "200 User") {
		t.Errorf("order: %s", text)
	}
	a.ok("put_response", one(m{"name": "User"}, m{"position": 1}), "never sent")
	a.ok("put_response", one(m{"name": "User"}, m{"position": 9}), "changed User")
	a.fails("put_response", one(m{"status": 200}, nil), "needs a name")
	a.fails("put_response", one(m{"name": "User", "status": 9}, nil), "response, status")
	a.fails("delete_response", m{"project": "shop", "method": "GET", "path": "/users/{id}", "name": "Nope"}, "Responses: Zero, No login, User.")
	a.ok("delete_response", m{"project": "shop", "method": "GET", "path": "/users/{id}", "name": "Zero"}, "deleted Zero")
	s.want("GET", "/shop/users/0", "", 403, "login")
	a.ok("get_endpoint", m{"project": "shop", "method": "POST", "path": "/pay"}, `"amount": 5`)

	a.ok("set_project", m{"project": "shop", "cors": true}, `"cors": true`)
	a.ok("delete_endpoint", m{"project": "shop", "method": "GET", "path": "/w"}, "GET /w")
	s.want("GET", "/shop/w", "", 404, "endpoint_not_found")

	spec := "openapi: 3.0.0\ninfo: {title: Pets}\npaths:\n  /pets/{petId}:\n    get:\n      responses:\n        '200': {content: {application/json: {schema: {properties: {id: {type: integer}}}}}}\n        '404': {description: Gone}\n"
	a.ok("import_mocks", m{"content": spec}, `"name": "pets"`, `"path": "/pets/{petId}"`, "404 Gone: header Prefer contains code=404")
	s.want("GET", "/pets/pets/9", "", 200, `"id": 9`)
	if r := s.fetch("GET", "/pets/pets/9", map[string]string{"Prefer": "code=404"}); r.StatusCode != 404 || r.Header.Get("X-Mocker-Error") != "" {
		t.Errorf("Prefer: %d", r.StatusCode)
	}
	a.fails("import_mocks", m{"content": spec}, `Set existing to "replace"`)

	a.fails("get_endpoint", m{"project": "nope", "method": "GET", "path": "/"}, "Projects: ")
	a.fails("put_endpoint", m{"project": "a b", "method": "GET", "path": "/"}, "project: Use letters")
	a.fails("put_endpoint", m{"project": "shop", "method": "GET", "path": "/z", "responses": []m{{"statusCode": 200}}}, `Response 1, unknown field "statusCode"`)
	a.fails("put_endpoint", m{"project": "shop", "method": "GET", "path": "/z", "responses": []m{{"status": 99}}}, "Response 1, status")
	a.fails("put_endpoint", m{"project": "shop", "method": "GET", "path": "/z", "extra": 1}, "unknown field")
	s.want("GET", "/shop/z", "", 404, "endpoint_not_found")
}

func TestMCPRefusesOtherSites(t *testing.T) {
	s := start(t, filepath.Join(t.TempDir(), "m.db"))
	req, _ := http.NewRequest("POST", s.URL+"/_mocker/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Origin", "https://evil.test")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Errorf("got %d, want 403", resp.StatusCode)
	}
}
