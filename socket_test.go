package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jootd/mocker/auth"
	"github.com/jootd/mocker/database"
	"github.com/jootd/mocker/socket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// wsMock is a WebSocket endpoint /food/orders/{id} with the given rules.
func wsMock(t *testing.T, rules ...string) (s server, project, endpoint int) {
	t.Helper()
	t.Parallel()
	s = start(t, filepath.Join(t.TempDir(), "m.db"))
	project = s.api("POST", "/projects", `{"name":"food"}`, 201)
	endpoint = s.api("POST", fmt.Sprintf("/sockets/projects/%d/endpoints", project), `{"path":"/orders/{id}"}`, 201)
	if len(rules) > 0 {
		for _, r := range s.rules(endpoint) {
			s.api("DELETE", fmt.Sprintf("/sockets/rules/%d", r), "", 204)
		}
	}
	for _, r := range rules {
		s.api("POST", fmt.Sprintf("/sockets/endpoints/%d/rules", endpoint), r, 201)
	}
	return s, project, endpoint
}

func (s server) get(path string, into any) {
	s.t.Helper()
	resp, body := s.do("GET", "/_mocker/api/sockets"+path, "")
	if resp.StatusCode != 200 {
		s.t.Fatalf("GET %s: %d %s", path, resp.StatusCode, body)
	}
	if err := json.Unmarshal([]byte(body), into); err != nil {
		s.t.Fatal(err)
	}
}

func (s server) rules(endpoint int) (ids []int) {
	var out struct{ Rules []struct{ ID int } }
	s.get(fmt.Sprintf("/endpoints/%d", endpoint), &out)
	for _, r := range out.Rules {
		ids = append(ids, r.ID)
	}
	return ids
}

func (s server) connections(endpoint int) (out []socket.Connection) {
	s.get(fmt.Sprintf("/endpoints/%d/connections", endpoint), &out)
	return out
}

func (s server) connection(id int64) (out socket.Detail) {
	s.get(fmt.Sprintf("/connections/%d", id), &out)
	return out
}

// until waits for something that happens in the background.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited too long for %s", what)
}

type app struct {
	t *testing.T
	*websocket.Conn
}

func (s server) dial(path string, options *websocket.DialOptions) (app, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ws, resp, err := websocket.Dial(ctx, s.URL+path, options)
	if ws != nil {
		s.t.Cleanup(func() { ws.CloseNow() })
	}
	return app{s.t, ws}, resp, err
}

func (s server) connect(path string) app {
	s.t.Helper()
	a, _, err := s.dial(path, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	return a
}

func (a app) send(text string) {
	a.t.Helper()
	if err := a.Write(context.Background(), websocket.MessageText, []byte(text)); err != nil {
		a.t.Fatal(err)
	}
}

func (a app) want(texts ...string) {
	a.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, want := range texts {
		if _, got, err := a.Read(ctx); err != nil || string(got) != want {
			a.t.Fatalf("got %q %v, want %q", got, err, want)
		}
	}
}

func (a app) wantClose(code websocket.StatusCode, reason string) {
	a.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		if _, _, err := a.Read(ctx); err != nil {
			if websocket.CloseStatus(err) != code || !strings.Contains(err.Error(), reason) {
				a.t.Fatalf("got %v, want %d %q", err, code, reason)
			}
			return
		}
	}
}

func TestSocketEchoAndHTTPStays(t *testing.T) {
	s, p, _ := wsMock(t)
	a := s.connect("/food/orders/42")
	a.send("hello")
	a.want("hello")
	a.send(`{"n": 12345678901234567890}`)
	a.want(`{"n":12345678901234567890}`)

	// Everything that isn't a mocked WebSocket is answered as before.
	s.want("GET", "/food/orders/42", "", 404, "endpoint_not_found")
	s.api("POST", fmt.Sprintf("/projects/%d/endpoints", p), `{"method":"GET","path":"/orders/{id}"}`, 201)
	s.want("GET", "/food/orders/42", "", 200, "{}")
	s.connect("/food/orders/42").send("still a WebSocket")
	for path, want := range map[string]string{"/food/nope": "endpoint_not_found", "/nope/orders/1": "project_not_found"} {
		_, resp, err := s.dial(path, nil)
		if err == nil || resp.StatusCode != 404 || resp.Header.Get("X-Mocker-Error") != want {
			t.Errorf("%s: %v %v", path, resp, err)
		}
	}
}

func TestSocketRules(t *testing.T) {
	s, _, e := wsMock(t,
		`{"name":"no login","on":"refuse","status":401,"body":{"error":"who are you, {{path.id}}?"},"conditions":[{"source":"query","name":"token","op":"absent"}]}`,
		`{"name":"hi","on":"connect","messages":[{"body":{"order":"{{path.id}}","token":"{{query.token}}"}}]}`,
		`{"name":"rest","format":"text","messages":[{"body":"what?"}]}`,
		// Goes above the catch-all, or it would never be used.
		`{"name":"track","conditions":[{"source":"body","name":"type","op":"equals","value":"track"},{"source":"query","name":"token","op":"equals","value":"abc"}],"messages":[{"body":{"status":"{{body.type}}ing"}},{"body":{"status":"cooking"},"delayMs":30}]}`,
		`{"name":"bye","matchMode":"contains","matchBody":{"type":"bye"},"messages":[{"body":{"ok":true}}],"closeCode":4001,"closeReason":"done"}`,
	)
	_, resp, err := s.dial("/food/orders/42", nil)
	if err == nil || resp.StatusCode != 401 {
		t.Fatalf("%v %v", resp, err)
	}
	a := s.connect("/food/orders/42?token=abc")
	a.want(`{"order":"42","token":"abc"}`)
	a.send(`{"type":"track"}`)
	a.want(`{"status":"tracking"}`, `{"status":"cooking"}`)
	a.send("x")
	a.want("what?")
	a.send(`{"type":"bye"}`)
	a.want(`{"ok":true}`)
	a.wantClose(4001, "done")

	until(t, "the connection to end", func() bool { return !s.connections(e)[0].Open })
	log := s.connections(e)
	if len(log) != 2 || log[1].Status != 401 || log[1].Outcome != socket.Refused {
		t.Fatalf("%+v", log)
	}
	if c := log[0]; c.Messages != 8 || c.Unanswered != 0 || c.CloseCode != 4001 || c.ClosedBy != "mocker" {
		t.Fatalf("%+v", c)
	}
}

func TestSocketKeepsOrderOfQuickAnswers(t *testing.T) {
	s, _, _ := wsMock(t)
	a := s.connect("/food/orders/1")
	var want []string
	for i := range 200 {
		want = append(want, fmt.Sprint("m", i))
		a.send(want[i])
	}
	a.want(want...)
}

func TestSocketRepeat(t *testing.T) {
	s, _, e := wsMock(t,
		`{"name":"prices","conditions":[{"source":"body","name":"sub","op":"present"}],"messages":[{"body":{"price":"{{body.sub}}"}}],"repeatMs":100}`)
	a := s.connect("/food/orders/1")
	a.send(`{"sub":"a"}`)
	a.want(`{"price":"a"}`, `{"price":"a"}`, `{"price":"a"}`)

	// Asked again, it starts over and doesn't send both.
	a.send(`{"sub":"b"}`)
	for {
		_, got, err := a.Read(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if string(got) == `{"price":"b"}` {
			break
		}
	}
	a.want(`{"price":"b"}`, `{"price":"b"}`, `{"price":"b"}`)

	// Edits reach a stream that is running.
	rule := fmt.Sprintf("/sockets/rules/%d", s.rules(e)[0])
	s.api("PUT", rule, `{"messages":[{"body":"new"}],"format":"text"}`, 200)
	until(t, "the new text", func() bool {
		_, got, err := a.Read(context.Background())
		return err == nil && string(got) == "new"
	})
	s.api("DELETE", rule, "", 204)
	time.Sleep(250 * time.Millisecond)
	before := s.connections(e)[0].Messages
	time.Sleep(250 * time.Millisecond)
	if after := s.connections(e)[0].Messages; after != before {
		t.Errorf("still sending after the rule was deleted: %d, then %d", before, after)
	}
}

func TestSocketEditsAndDeletionReachOpenConnections(t *testing.T) {
	s, p, e := wsMock(t)
	a, b := s.connect("/food/orders/1"), s.connect("/food/orders/2")
	s.api("PUT", fmt.Sprintf("/sockets/rules/%d", s.rules(e)[0]), `{"messages":[{"body":"edited"}]}`, 200)
	a.send("x")
	a.want("edited")

	s.api("DELETE", fmt.Sprintf("/sockets/endpoints/%d", e), "", 204)
	a.wantClose(websocket.StatusGoingAway, "deleted")
	b.wantClose(websocket.StatusGoingAway, "deleted")

	// The HTTP side deletes projects; their WebSockets go too.
	s.api("POST", fmt.Sprintf("/sockets/projects/%d/endpoints", p), `{"path":"/again"}`, 201)
	c := s.connect("/food/again")
	s.api("DELETE", fmt.Sprintf("/projects/%d", p), "", 204)
	c.wantClose(websocket.StatusGoingAway, "deleted")
}

func TestSocketOrigins(t *testing.T) {
	s, p, e := wsMock(t)
	from := func(origin string) (app, *http.Response, error) {
		return s.dial("/food/orders/1", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
	}
	if _, _, err := from(s.URL); err != nil {
		t.Error("same origin:", err)
	}
	if _, resp, err := from("http://localhost:3000"); err == nil || resp.StatusCode != 403 {
		t.Errorf("CORS is off: %v %v", resp, err)
	}
	if c := s.connections(e)[0]; c.Outcome != socket.OriginRefused {
		t.Errorf("%+v", c)
	}
	s.api("PUT", fmt.Sprintf("/projects/%d", p), `{"name":"food","cors":true}`, 200)
	if _, _, err := from("http://localhost:3000"); err != nil {
		t.Error("CORS is on:", err)
	}
}

func TestSocketProtocolAndSize(t *testing.T) {
	s, _, e := wsMock(t)
	a, _, err := s.dial("/food/orders/1", &websocket.DialOptions{Subprotocols: []string{"graphql-ws", "other"}})
	if err != nil || a.Subprotocol() != "graphql-ws" {
		t.Fatalf("%v", err)
	}
	a.SetReadLimit(-1)
	big := strings.Repeat("x", 1<<20-1)
	a.send(big)
	a.want(big)
	a.send(big + "xxx")
	a.wantClose(websocket.StatusMessageTooBig, "")
	until(t, "the end", func() bool { return s.connections(e)[0].CloseCode == 1009 })
}

func TestSocketSendNow(t *testing.T) {
	s, _, e := wsMock(t)
	send := fmt.Sprintf("/_mocker/api/sockets/endpoints/%d/send", e)
	s.want("POST", send, `{"body":"{}"}`, 409, "Nobody is connected")

	a, b := s.connect("/food/orders/1"), s.connect("/food/orders/2")
	until(t, "both connections", func() bool { return len(s.connections(e)) == 2 })
	s.want("POST", send, `{"body":"{\"order\": {{path.id}}}"}`, 201, `"sent":2`)
	a.want(`{"order": 1}`)
	b.want(`{"order": 2}`)

	s.want("POST", send, `{"body":"{{uuid}}","format":"text","template":false}`, 201, `"sent":2`)
	a.want("{{uuid}}")
	b.want("{{uuid}}")

	only := s.connections(e)[0] // the newest, b
	s.want("POST", send, fmt.Sprintf(`{"body":"1","connection":%d}`, only.ID), 201, `"sent":1`)
	b.want("1")
	if d := s.connection(only.ID); len(d.Lines) != 3 || !d.Lines[2].ByHand || d.Lines[2].Incoming {
		t.Errorf("%+v", d.Lines)
	}
	s.want("POST", send, `{"body":"{"}`, 422, "Not valid JSON")
	s.want("POST", send, `{"body":"{{nope}}"}`, 422, "unknown placeholder")

	b.Close(websocket.StatusNormalClosure, "bye")
	until(t, "b to leave", func() bool { return !s.connection(only.ID).Open })
	if d := s.connection(only.ID); d.ClosedBy != "app" || d.CloseCode != 1000 || d.CloseReason != "bye" {
		t.Errorf("%+v", d.Connection)
	}
	s.want("POST", send, fmt.Sprintf(`{"body":"1","connection":%d}`, only.ID), 409, "closed")
}

func TestSocketReplyFromLog(t *testing.T) {
	s, _, e := wsMock(t, `{"name":"track","conditions":[{"source":"body","name":"type","op":"equals","value":"track"}],"messages":[{"body":{}}]}`)
	a, _, err := s.dial("/food/orders/1", &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer secret"}}})
	if err != nil {
		t.Fatal(err)
	}
	a.send(`{"type":"cancel"}`)
	a.send("ping")
	until(t, "the messages", func() bool { return s.connections(e)[0].Unanswered == 2 })
	id := s.connections(e)[0].ID
	d := s.connection(id)
	if got := d.Lines[0].Checks; len(got) != 1 || got[0].Reason != `Body field type is "cancel", expected "track".` {
		t.Errorf("%+v", got)
	}
	if got := d.Lines[1].Checks[0].Reason; !strings.Contains(got, "the message is not JSON") {
		t.Errorf("%q", got)
	}
	if raw, _ := json.Marshal(d); strings.Contains(string(raw), "secret") {
		t.Error("the log shows a credential")
	}
	for line := 1; line <= 2; line++ {
		s.api("POST", fmt.Sprintf("/sockets/connections/%d/reply", id), fmt.Sprintf(`{"line":%d}`, line), 201)
	}
	a.send(`{"type":"cancel","other":1}`)
	a.want("{}")
	a.send("ping")
	a.want("{}")
}

func TestSocketValidation(t *testing.T) {
	s, p, e := wsMock(t)
	rules := fmt.Sprintf("/_mocker/api/sockets/endpoints/%d/rules", e)
	for body, want := range map[string]string{
		`{"messages":[]}`:                                                                       "Add a message",
		`{"messages":[{"body":"{"}]}`:                                                           "Message 1: Not valid JSON",
		`{"messages":[{"body":"{{path.nope}}"}]}`:                                               "no {nope} parameter",
		`{"messages":[{"body":"1","delayMs":60001}]}`:                                           "delay",
		`{"messages":[{"body":"1"}],"repeatMs":5}`:                                              "repeatMs",
		`{"messages":[{"body":"1"}],"repeatMs":500,"closeCode":1000}`:                           "not both",
		`{"closeCode":1006}`:                                                                    "closeCode",
		`{"closeCode":1000,"closeReason":"` + strings.Repeat("x", 124) + `"}`:                   "closeReason",
		`{"on":"refuse","status":200}`:                                                          "400 to 599",
		`{"on":"refuse","messages":[{"body":"1"}]}`:                                             "gets no messages",
		`{"on":"connect","matchMode":"exact","messages":[{"body":"1"}]}`:                        "no message yet",
		`{"on":"later","messages":[{"body":"1"}]}`:                                              "Choose message, connect or refuse",
		`{"messages":[{"body":"1"}],"conditions":[{"source":"path","name":"x","op":"equals"}]}`: "no {x} parameter",
	} {
		s.want("POST", rules, body, 422, want)
	}
	s.want("POST", rules, `{"mesages":[]}`, 400, "mesages")
	s.want("POST", rules, `{"messages":[{"body":"1","delay":1}]}`, 400, "delay")
	endpoints := fmt.Sprintf("/_mocker/api/sockets/projects/%d/endpoints", p)
	s.want("POST", endpoints, `{"path":"orders/{other}"}`, 422, "already exists")
	s.want("POST", endpoints, `{"path":"/a b"}`, 422, "Leave out spaces")
	s.want("POST", "/_mocker/api/sockets/projects/999/endpoints", `{"path":"/x"}`, 404, "")

	s.want("POST", rules, `{"messages":[{"body":"{{path.id}}"}]}`, 201, "")
	s.want("PUT", fmt.Sprintf("/_mocker/api/sockets/endpoints/%d", e), `{"path":"/orders"}`, 422, "uses {id}")

	// What a form on another site could send.
	resp, err := http.Post(s.URL+endpoints, "text/plain", strings.NewReader(`{"path":"/evil"}`))
	if err != nil || resp.StatusCode != 415 {
		t.Errorf("%v %v", resp, err)
	}
	resp.Body.Close()
}

func TestSocketRuleEditing(t *testing.T) {
	s, _, e := wsMock(t)
	first := s.rules(e)[0]
	path := fmt.Sprintf("/_mocker/api/sockets/rules/%d", first)
	s.want("PUT", path, `{"name":"x","rev":"old"}`, 409, "Someone else")
	s.want("PUT", path, `{"name":"x"}`, 200, `"name":"x"`)
	second := s.api("POST", fmt.Sprintf("/sockets/rules/%d/duplicate", first), "", 201)
	order := fmt.Sprintf("/sockets/endpoints/%d/rules/order", e)
	s.api("PUT", order, fmt.Sprintf(`{"ids":[%d,%d]}`, second, first), 204)
	if got := s.rules(e); got[0] != second || got[1] != first {
		t.Error(got)
	}
	s.api("PUT", order, fmt.Sprintf(`{"ids":[%d]}`, second), 400)
}

func TestSocketExportImport(t *testing.T) {
	s, p, _ := wsMock(t, `{"name":"a","on":"connect","messages":[{"body":{"x":1},"delayMs":5}],"repeatMs":1000}`, `{"name":"b","on":"refuse","status":503}`)
	export := fmt.Sprintf("/_mocker/api/sockets/projects/%d/export", p)
	_, before := s.do("GET", export, "")
	other := s.api("POST", "/projects", `{"name":"copy"}`, 201)
	s.api("POST", fmt.Sprintf("/sockets/projects/%d/import", other), before, 201)
	s.api("POST", fmt.Sprintf("/sockets/projects/%d/import", other), before, 201) // replaces
	if _, after := s.do("GET", fmt.Sprintf("/_mocker/api/sockets/projects/%d/export", other), ""); after != before {
		t.Errorf("%s\n%s", before, after)
	}
	imports := fmt.Sprintf("/_mocker/api/sockets/projects/%d/import", other)
	s.want("POST", imports, `{"mocker":1,"projects":[]}`, 400, "isn't an export")
	s.want("POST", imports, `{"mockerSockets":1,"endpoints":[{"path":"/new"},{"path":"/bad","rules":[{"on":"refuse","status":1}]}]}`, 400, "/bad: Rule 1, status")
	if _, after := s.do("GET", fmt.Sprintf("/_mocker/api/sockets/projects/%d/export", other), ""); after != before {
		t.Error("a failed import changed something")
	}
	// The export of HTTP mocks doesn't know about any of this.
	if _, http := s.do("GET", "/_mocker/api/export", ""); strings.Contains(http, "orders") {
		t.Error(http)
	}
}

func TestSocketShutdown(t *testing.T) {
	t.Parallel()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	guard, err := auth.New(context.Background(), db, auth.Options{Off: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	h, err := newHandler(ctx, db, guard, "")
	if err != nil {
		t.Fatal(err)
	}
	s := serve(t, h)
	p := s.api("POST", "/projects", `{"name":"food"}`, 201)
	s.api("POST", fmt.Sprintf("/sockets/projects/%d/endpoints", p), `{"path":"/x"}`, 201)
	a := s.connect("/food/x")
	stop()
	a.wantClose(websocket.StatusGoingAway, "shutting down")
}

func TestSocketAdminNeedsLogin(t *testing.T) {
	t.Parallel()
	s := startWith(t, filepath.Join(t.TempDir(), "m.db"), auth.Options{User: "admin", Password: "correct horse battery"})
	s.want("GET", "/_mocker/api/sockets/projects/1/endpoints", "", 401, "")
	s.want("POST", "/_mocker/api/sockets/endpoints/1/send", `{"body":"1"}`, 401, "")
	s.want("POST", "/_mocker/mcp/sockets", `{}`, 401, "")
}

// A Mocker without this feature must still open the database.
func TestSocketLeavesDatabaseVersion(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "m.db")
	version := func() (v int) {
		db, err := database.Open(context.Background(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.Get(&v, `PRAGMA user_version`); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := version()
	start(t, path)
	start(t, path) // the tables exist now
	if after := version(); after != before {
		t.Errorf("version %d became %d", before, after)
	}
}

func TestSocketMCP(t *testing.T) {
	s, _, _ := wsMock(t)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: s.URL + "/_mocker/mcp/sockets"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	a := agent{t, session}

	a.fails("put_websocket", m{"project": "nope", "path": "/x"}, "no project")
	a.fails("put_websocket", m{"project": "food", "path": "/x", "rules": []m{{"on": "refuse", "status": 1}}}, "Rule 1, status")
	a.ok("put_websocket", m{"project": "food", "path": "/x", "rules": []m{
		{"name": "all", "messages": []m{{"body": m{"a": 1}}}}, {"name": "never", "messages": []m{{"body": "1"}}},
	}}, "ws://", "/food/x", "never used")
	conn := s.connect("/food/x")
	conn.send("hi")
	conn.want(`{"a":1}`)
	a.ok("send_message", m{"project": "food", "path": "/x", "body": m{"b": 2}}, `"sent": 1`)
	conn.want(`{"b":2}`)
	var list struct{ Connections []socket.Connection }
	if err := json.Unmarshal([]byte(a.ok("list_connections", m{"project": "food", "path": "x"}, "connected")), &list); err != nil {
		t.Fatal(err)
	}
	a.ok("get_connection", m{"id": list.Connections[0].ID}, `"body": "hi"`, `"byHand": true`)
	a.ok("list_websockets", m{"project": "food"}, "/orders/{id}", "{{body}}")
	a.ok("delete_websocket", m{"project": "food", "path": "/x"}, "deleted")
	conn.wantClose(websocket.StatusGoingAway, "deleted")
	a.fails("delete_websocket", m{"project": "food", "path": "/x"}, "no WebSocket endpoint")
}

const asyncDoc = `{"asyncapi":"3.0.0","info":{"title":"T"},"channels":{"c":{"address":"/live","messages":{
	"ping":{"payload":{"type":"object","properties":{"op":{"const":"ping"},"id":{"type":"integer"}}}},
	"pong":{"payload":{"type":"object","properties":{"op":{"const":"pong"},"id":{"type":"integer"}}}},
	"hello":{"payload":{"const":"hello"}},"later":{"payload":{"const":"later"}}}}},
	"operations":{
		"a":{"action":"receive","channel":{"$ref":"#/channels/c"},"messages":[{"$ref":"#/channels/c/messages/ping"}],"reply":{"messages":[{"$ref":"#/channels/c/messages/pong"}]}},
		"b":{"action":"send","channel":{"$ref":"#/channels/c"},"messages":[{"$ref":"#/channels/c/messages/hello"},{"$ref":"#/channels/c/messages/later"}]}}}`

func TestSocketConvert(t *testing.T) {
	s, p, _ := wsMock(t)
	export := fmt.Sprintf("/_mocker/api/sockets/projects/%d/export", p)
	_, before := s.do("GET", export, "")
	resp, body := s.do("POST", fmt.Sprintf("/_mocker/api/sockets/projects/%d/convert", p), asyncDoc)
	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if _, after := s.do("GET", export, ""); after != before {
		t.Error("converting changed something")
	}
	var c struct {
		Endpoints []struct {
			Path  string            `json:"path"`
			Rules []json.RawMessage `json:"rules"`
		} `json:"endpoints"`
	}
	if err := json.Unmarshal([]byte(body), &c); err != nil {
		t.Fatal(err)
	}
	file, _ := json.Marshal(m{"mockerSockets": 1, "endpoints": c.Endpoints})
	s.api("POST", fmt.Sprintf("/sockets/projects/%d/import", p), string(file), 201)
	a := s.connect("/food/live")
	a.send(`{"op":"ping","id":"x1"}`)
	a.want("{\n  \"op\": \"pong\",\n  \"id\": \"x1\"\n}")
	s.want("POST", fmt.Sprintf("/_mocker/api/sockets/projects/%d/convert", p), "nothing", 400, "neither")
	s.want("POST", "/_mocker/api/sockets/projects/999/convert", asyncDoc, 404, "")
}

func TestSocketMCPImport(t *testing.T) {
	s, _, _ := wsMock(t)
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: s.URL + "/_mocker/mcp/sockets"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	a := agent{t, session}
	a.fails("import_websockets", m{"project": "food", "content": "x"}, "neither")
	a.ok("import_websockets", m{"project": "food", "content": asyncDoc}, "/food/live", `"not_sent"`, "later")
	conn := s.connect("/food/live")
	conn.want(`"hello"`)
	_, file := s.do("GET", "/_mocker/api/sockets/projects/1/export", "")
	a.ok("import_websockets", m{"project": "food", "content": file}, "/food/live", "/orders/{id}")
}
