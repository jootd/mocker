package socket

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/web/api"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const mcpInstructions = `Mocker serves fake WebSocket backends. An endpoint answers at the ws:// URL the tools return. Changes are live as soon as a tool returns, also for apps that are already connected.

An endpoint has rules, checked top to bottom; the first match is used. "refuse" and "connect" rules are checked once, when an app connects. Without a match the connection is accepted silently. "message" rules are checked for every message from the app. Without a match nothing is sent, and get_connection says why.

Typical loop: put_websocket, run the code under test, then list_connections and get_connection to read both sides of the conversation. send_message pushes something to apps that are connected right now.`

const ruleSchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "name": {"type": "string", "description": "Short label, shown in the UI and the log."},
    "on": {"enum": ["message", "connect", "refuse"], "default": "message", "description": "message: for each message from the app. connect: once connected. refuse: reject the handshake with status and body."},
    "conditions": {
      "type": "array",
      "description": "All must hold. Leave out to match always.",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["source", "name", "op"],
        "properties": {
          "source": {"enum": ["query", "header", "path", "body"], "description": "query, header and path come from the handshake. body is a field of the message, for message rules only."},
          "name": {"type": "string", "description": "Query parameter, header, path parameter without braces, or message field: type, user.email, items.0.sku."},
          "op": {"enum": ["equals", "contains", "regex", "present", "absent"]},
          "value": {"type": "string"}
        }
      }
    },
    "matchMode": {"enum": ["any", "contains", "exact", "schema"], "default": "any", "description": "How the whole message is compared with matchBody."},
    "matchBody": {"description": "JSON fields, exact message or JSON Schema, depending on matchMode."},
    "format": {"enum": ["json", "text"], "default": "json", "description": "Format of messages and body."},
    "template": {"type": "boolean", "default": true, "description": "Fill in {{path.id}}, {{query.x}}, {{header.X}}, {{body.field}} (the message), {{uuid}}, {{now}}, {{timestamp}} and {{randomInt 1 100}}."},
    "messages": {
      "type": "array",
      "description": "Sent in order. Required for connect and message rules, unless they only close.",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["body"],
        "properties": {
          "body": {"description": "JSON value or string."},
          "delayMs": {"type": "integer", "minimum": 0, "maximum": 60000, "default": 0, "description": "Wait after the message before it."}
        }
      }
    },
    "repeatMs": {"type": "integer", "minimum": 0, "maximum": 60000, "default": 0, "description": "Send all messages again after this long, until the connection ends. At least 100; 0 sends them once."},
    "closeCode": {"type": "integer", "default": 0, "description": "Close the connection after the messages, for example 1000 (normal) or 1011 (server error). 0 keeps it open."},
    "closeReason": {"type": "string"},
    "status": {"type": "integer", "minimum": 400, "maximum": 599, "default": 401, "description": "For refuse."},
    "body": {"description": "For refuse: the HTTP body."}
  }
}`

const (
	projectProp = `"project": {"type": "string", "description": "Project name, the first part of its URLs."}`
	pathProp    = projectProp + `, "path": {"type": "string", "description": "Path within the project. {id} matches any one segment: /orders/{id}."}`
)

func schema(properties string, required ...string) json.RawMessage {
	req, _ := json.Marshal(append([]string{}, required...))
	return json.RawMessage(`{"type": "object", "additionalProperties": false, "properties": {` + properties + `}, "required": ` + string(req) + `}`)
}

// toolbox runs tools for one HTTP request; base is where apps connect.
type toolbox struct {
	*Server
	base string
}

// MCP lets coding agents manage WebSocket mocks. It is a server of its own, so
// the tools for HTTP mocks stay as they are. The caller checks the token.
func (s *Server) MCP(publicURL string) http.Handler {
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		base := publicURL
		if base == "" {
			base = "http://" + r.Host
			if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
				base = "https://" + r.Host
			}
		}
		return toolbox{s, "ws" + strings.TrimPrefix(base, "http")}.server()
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true,
		// Package auth covers this, and it would break reverse proxies.
		DisableLocalhostProtection: true, MaxRequestBodyBytes: maxBody})
	return http.NewCrossOriginProtection().Handler(h)
}

func (t toolbox) server() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "mocker-websockets", Title: "Mocker WebSockets", Version: "1.0.0"}, &mcp.ServerOptions{Instructions: mcpInstructions})
	yes, no := true, false
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}
	replaces := &mcp.ToolAnnotations{DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no}
	sends := &mcp.ToolAnnotations{DestructiveHint: &no, OpenWorldHint: &no}

	tool(s, "list_websockets", "List a project's WebSocket endpoints with their rules.", schema(projectProp, "project"), readOnly, t.list)
	tool(s, "put_websocket", "Create a WebSocket endpoint in an existing project, or replace all rules of one. To change a rule, get them with list_websockets and send all of them back.",
		schema(pathProp+`, "rules": {"type": "array", "description": "Left out: one rule that echoes every message.", "items": `+ruleSchema+`}`, "project", "path"), replaces, t.putEndpoint)
	tool(s, "import_websockets", "Create WebSocket endpoints in an existing project from an AsyncAPI 2.x or 3.x document (JSON or YAML), a HAR recording, or an export of WebSocket mocks. Endpoints with the same path are replaced. An AsyncAPI document doesn't say when the server sends something by itself: the first such message is sent on connect, the others are returned as not_sent, for you to place with put_websocket.",
		schema(projectProp+`, "content": {"type": "string", "description": "The whole file."}, "side": {"enum": ["server", "app"], "default": "server", "description": "Which program an AsyncAPI document describes. Sending and receiving swap with it."}`, "project", "content"), replaces, t.importAny)
	tool(s, "delete_websocket", "Delete a WebSocket endpoint and close its connections.", schema(pathProp, "project", "path"), replaces, t.delete)
	tool(s, "list_connections", "List the connections to an endpoint, newest first, open and closed. Kept in memory only.", schema(pathProp, "project", "path"), readOnly, t.listConns)
	tool(s, "get_connection", "Get the handshake and the latest messages of one connection, with the reason when a message got no answer.", schema(`"id": {"type": "integer"}`, "id"), readOnly, t.getConn)
	tool(s, "send_message", "Send a message now to the apps connected to an endpoint. It changes no mock.",
		schema(pathProp+`, "body": {"description": "JSON value or string."}, "format": {"enum": ["json", "text"], "default": "json"}, "template": {"type": "boolean", "default": true}, "connection": {"type": "integer", "description": "An id from list_connections. Left out: all."}`, "project", "path", "body"), sends, t.sendMessage)
	return s
}

// tool registers fn. Its errors go back to the agent as text it can act on.
func tool[In any](s *mcp.Server, name, description string, input json.RawMessage, hints *mcp.ToolAnnotations, fn func(context.Context, In) (any, error)) {
	s.AddTool(&mcp.Tool{Name: name, Description: description, InputSchema: input, Annotations: hints},
		func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var in In
			var out any
			args := req.Params.Arguments
			if len(args) == 0 {
				args = json.RawMessage(`{}`)
			}
			err := strict(args, &in)
			if err != nil {
				err = bad("Invalid arguments: " + err.Error())
			} else {
				out, err = fn(ctx, in)
			}
			if err != nil {
				text := "Something went wrong on the Mocker server. Its log has the details."
				var p problem
				if errors.As(err, &p) {
					text = p.message
					if len(p.fields) > 0 {
						text = p.fields.first()
					}
				} else {
					log.Printf("mcp %s: %v", name, err)
				}
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
			}
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			enc.SetIndent("", "  ")
			_ = enc.Encode(out)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.TrimSpace(b.String())}}}, nil
		})
}

func (t toolbox) project(ctx context.Context, name string) (mocks.Project, error) {
	all, err := t.projects.Projects(ctx)
	if err != nil {
		return mocks.Project{}, err
	}
	for _, p := range all {
		if p.Name == name {
			return p, nil
		}
	}
	return mocks.Project{}, bad(fmt.Sprintf("There is no project %q. Create it in the UI, or with set_project of the MCP server at /_mocker/mcp.", name))
}

type target struct {
	Project string `json:"project"`
	Path    string `json:"path"`
}

func (t toolbox) endpoint(ctx context.Context, in target) (mocks.Project, Endpoint, bool, error) {
	want := Endpoint{Path: api.NormalizePath(in.Path)}
	p, err := t.project(ctx, in.Project)
	if err != nil {
		return p, want, false, err
	}
	want.ProjectID = p.ID
	all, err := t.store.endpoints(ctx, p.ID)
	if err != nil {
		return p, want, false, err
	}
	for _, e := range all {
		if api.SamePath(e.Path, want.Path) {
			return p, e, true, nil
		}
	}
	return p, want, false, nil
}

func (t toolbox) existing(ctx context.Context, in target) (Endpoint, error) {
	p, e, ok, err := t.endpoint(ctx, in)
	if err == nil && !ok {
		err = bad(fmt.Sprintf("%s has no WebSocket endpoint %s. list_websockets shows what it has.", p.Name, e.Path))
	}
	return e, err
}

type endpointView struct {
	URL     string    `json:"url"`
	Path    string    `json:"path"`
	Rules   []Content `json:"rules"`
	Warning string    `json:"warning,omitempty"`
}

func (t toolbox) view(ctx context.Context, p mocks.Project, e Endpoint) (endpointView, error) {
	out := endpointView{URL: t.base + "/" + p.Name + e.Path, Path: e.Path, Rules: []Content{}}
	rules, err := t.store.rules(ctx, e.ID)
	for i, r := range rules {
		out.Rules = append(out.Rules, r.Content)
		for _, above := range rules[:i] {
			if above.catchAll() && above.samePhase(r.Content) {
				out.Warning = fmt.Sprintf("Rule %d is never used: %q above it always matches.", i+1, above.Name)
			}
		}
	}
	return out, err
}

func (t toolbox) list(ctx context.Context, in struct {
	Project string `json:"project"`
}) (any, error) {
	p, err := t.project(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	endpoints, err := t.store.endpoints(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := []endpointView{}
	for _, e := range endpoints {
		v, err := t.view(ctx, p, e)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return map[string]any{"endpoints": out}, nil
}

func (t toolbox) putEndpoint(ctx context.Context, in struct {
	target
	Rules []json.RawMessage `json:"rules"`
}) (any, error) {
	p, e, _, err := t.endpoint(ctx, in.target)
	if err != nil {
		return nil, err
	}
	e.Path = api.NormalizePath(in.Path) // parameters may have new names
	if err := invalid(checkEndpoint(e, nil)); err != nil {
		return nil, err
	}
	rules, err := readRules(in.Rules, e.Path)
	if err != nil {
		return nil, err
	}
	ids, err := t.store.put(ctx, branch{e, rules})
	if err != nil {
		return nil, err
	}
	if err := t.reload(context.WithoutCancel(ctx)); err != nil {
		return nil, err
	}
	e.ID = ids[0]
	return t.view(ctx, p, e)
}

func (t toolbox) importAny(ctx context.Context, in struct {
	Project string `json:"project"`
	Content string `json:"content"`
	Side    string `json:"side"`
}) (any, error) {
	p, err := t.project(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	type left struct {
		Path string `json:"path"`
		unprompted
	}
	var out struct {
		Endpoints any      `json:"endpoints"`
		NotSent   []left   `json:"not_sent,omitempty"`
		Notes     []string `json:"notes,omitempty"`
	}
	raw := []byte(in.Content)
	var probe file
	if json.Unmarshal(raw, &probe) != nil || probe.Version == 0 {
		c, err := convert(raw, in.Side == "app")
		if err != nil {
			return nil, err
		}
		out.Notes = c.Notes
		for i, e := range c.Endpoints {
			for j, u := range e.Unprompted {
				if j > 0 {
					out.NotSent = append(out.NotSent, left{e.Path, u})
					continue
				}
				rule := blank()
				rule.Name, rule.On, rule.Format, rule.Template = u.Name, OnConnect, u.Format, false
				rule.Messages = mocks.List[Message]{{Body: u.Body}}
				c.Endpoints[i].Rules = append(c.Endpoints[i].Rules, rule)
			}
		}
		if raw, err = json.Marshal(map[string]any{"mockerSockets": fileVersion, "endpoints": c.Endpoints}); err != nil {
			return nil, err
		}
	}
	if _, err := t.importFile(ctx, raw, p.ID); err != nil {
		return nil, err
	}
	if err := t.reload(context.WithoutCancel(ctx)); err != nil {
		return nil, err
	}
	all, err := t.list(ctx, struct {
		Project string `json:"project"`
	}{in.Project})
	if err != nil {
		return nil, err
	}
	out.Endpoints = all.(map[string]any)["endpoints"]
	return out, nil
}

func (t toolbox) delete(ctx context.Context, in target) (any, error) {
	e, err := t.existing(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := t.store.removeEndpoint(ctx, e.ID); err != nil {
		return nil, err
	}
	return map[string]string{"deleted": e.Path}, t.reload(context.WithoutCancel(ctx))
}

func (t toolbox) listConns(ctx context.Context, in target) (any, error) {
	e, err := t.existing(ctx, in)
	return map[string]any{"connections": t.log.list(e.ID)}, err
}

func (t toolbox) getConn(_ context.Context, in struct {
	ID int64 `json:"id"`
}) (any, error) {
	d, ok := t.log.get(in.ID)
	if !ok {
		return nil, bad("This connection is no longer in the log. list_connections shows the current ones.")
	}
	return d, nil
}

func (t toolbox) sendMessage(ctx context.Context, in struct {
	target
	Body       json.RawMessage `json:"body"`
	Format     Format          `json:"format"`
	Template   *bool           `json:"template"`
	Connection int64           `json:"connection"`
}) (any, error) {
	e, err := t.existing(ctx, in.target)
	if err != nil {
		return nil, err
	}
	body, err := textOf(in.Body)
	if err != nil {
		return nil, err
	}
	if in.Format == "" {
		in.Format = JSON
	}
	sent, err := t.sendByHand(ctx, e.ID, sendRequest{body, in.Format, in.Template == nil || *in.Template, in.Connection})
	return map[string]int{"sent": sent}, err
}
