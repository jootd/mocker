package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/jootd/mocker/bundle"
	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/reqlog"
	"github.com/jootd/mocker/router"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const mcpInstructions = `Mocker serves fake HTTP backends. Each project groups endpoints, which answer at {base}/{project}{path}. Changes are live as soon as a tool returns.

Typical loop: import_mocks or put_endpoint to create the backend, point the code under test at the project's URL, run it, then list_requests with unanswered_only to see the calls no mock answered and why. An unmatched call gets a 404 with an X-Mocker-Error header; a mocked 404 has no such header.

An endpoint's responses are checked top to bottom and the first match is sent, so put specific responses first and a catch-all (no conditions, matchMode "any") last.`

const (
	maxListed   = 200
	maxImported = 20 // endpoints shown after an import
)

// Written by hand: agents rely on these descriptions to get mocks right.
const responseSchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "name": {"type": "string", "description": "Short label, shown in the UI and the request log."},
    "conditions": {
      "type": "array",
      "description": "All must hold. Combine with matchMode, for example a schema plus body currency equals XXX. Leave out to match any request.",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["source", "name", "op"],
        "properties": {
          "source": {"enum": ["query", "header", "path", "body"]},
          "name": {"type": "string", "description": "Query parameter, header, path parameter without braces, or a field of a JSON or form body: currency, user.email, items.0.sku."},
          "op": {"enum": ["equals", "contains", "regex", "present", "absent"]},
          "value": {"type": "string", "description": "Always a string: body numbers and booleans are compared as text, and one matching item of a list is enough. Not used by present and absent. Regexes use Go syntax and are not anchored."}
        }
      }
    },
    "matchMode": {"enum": ["any", "contains", "exact", "schema"], "default": "any", "description": "How the request body must relate to matchBody. contains: the JSON body includes these fields. schema: matchBody is a JSON Schema."},
    "matchBody": {"description": "A JSON value, or text."},
    "status": {"type": "integer", "minimum": 200, "maximum": 599, "default": 200},
    "contentType": {"type": "string", "default": "application/json", "description": "Empty: no Content-Type header is sent."},
    "headers": {"type": "array", "items": {"type": "object", "additionalProperties": false, "required": ["name", "value"], "properties": {"name": {"type": "string"}, "value": {"type": "string"}}}},
    "body": {"description": "A JSON value, or text. Placeholders are filled in per request: {{path.id}}, {{query.page|1}}, {{header.X-Id}}, {{body.user.email}}, {{method}}, {{uuid}}, {{now}}, {{timestamp}}, {{randomInt 1 100}}. To get a number instead of a string, pass the whole body as text with the placeholder unquoted: \"{\\\"id\\\": {{path.id}}}\". Default {}."},
    "template": {"type": "boolean", "default": true, "description": "Set to false to send double braces as written."},
    "delayMs": {"type": "integer", "minimum": 0, "maximum": 60000, "default": 0}
  }
}`

func schema(properties string, required ...string) json.RawMessage {
	req, _ := json.Marshal(append([]string{}, required...))
	return json.RawMessage(`{"type": "object", "additionalProperties": false, "properties": {` + properties + `}, "required": ` + string(req) + `}`)
}

const (
	projectProp  = `"project": {"type": "string", "description": "Project name, the first part of its URLs."}`
	endpointProp = projectProp + `, "method": {"enum": ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"]}, "path": {"type": "string", "description": "Path within the project. {id} matches any one segment: /users/{id}."}`
)

// toolbox runs tools for one HTTP request; base is the address the agent used.
type toolbox struct {
	*API
	base string
}

// MCP lets coding agents manage mocks and read the request log. Without a
// publicURL, tools show the address the agent itself used.
func (a *API) MCP(publicURL string) http.Handler {
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if publicURL != "" {
			return toolbox{a, publicURL}.server()
		}
		scheme := "http"
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		return toolbox{a, scheme + "://" + r.Host}.server()
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true,
		// Package auth covers this, and it would break reverse proxies.
		DisableLocalhostProtection: true, MaxRequestBodyBytes: maxBody})
	// Web pages on other sites must not be able to drive the tools.
	return http.NewCrossOriginProtection().Handler(h)
}

func (t toolbox) server() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "mocker", Title: "Mocker", Version: "1.0.0"}, &mcp.ServerOptions{Instructions: mcpInstructions})
	yes, no := true, false
	readOnly := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &no}
	replaces := &mcp.ToolAnnotations{DestructiveHint: &yes, IdempotentHint: true, OpenWorldHint: &no}

	tool(s, "list_mocks", "List the projects, or one project's endpoints with a line per response.",
		schema(projectProp+`, "search": {"type": "string", "description": "Only endpoints whose method and path contain this text."}`), readOnly, t.listMocks)
	tool(s, "get_endpoint", "Get one endpoint with its full responses, in the form put_endpoint takes.",
		schema(endpointProp, "project", "method", "path"), readOnly, t.getMock)
	tool(s, "put_endpoint", "Create an endpoint, or replace all responses of an existing one. Creates the project if needed. To add or change a single response, use put_response.",
		schema(endpointProp+`, "responses": {"type": "array", "description": "Checked top to bottom, first match wins. Left out: one response, 200 with {}.", "items": `+responseSchema+`}`, "project", "method", "path"), replaces, t.putMock)
	tool(s, "put_response", "Add one response to an existing endpoint, or change the one with the same name. When changing, fields you leave out keep their value. The other responses are not touched.",
		schema(endpointProp+`, "response": `+responseSchema+`, "position": {"type": "integer", "minimum": 1, "description": "Where it is checked, 1 is first. Left out: an existing response stays where it is, a new one goes last but above a final catch-all."}`, "project", "method", "path", "response"), replaces, t.putResponse)
	tool(s, "delete_response", "Delete one response from an endpoint, by name.",
		schema(endpointProp+`, "name": {"type": "string"}`, "project", "method", "path", "name"), replaces, t.deleteResponse)
	tool(s, "delete_endpoint", "Delete an endpoint and its responses.",
		schema(endpointProp, "project", "method", "path"), replaces, t.deleteMock)
	tool(s, "set_project", "Create an empty project, or switch CORS on an existing one. CORS lets web pages on other origins call the mocks.",
		schema(projectProp+`, "cors": {"type": "boolean"}`, "project"), replaces, t.setProject)
	tool(s, "import_mocks", "Create a project from an OpenAPI 3.x or Swagger 2.0 document (JSON or YAML) or a Mocker export. Error responses from a spec are sent when the client asks with the header 'Prefer: code=404'. For large files, skip this tool and run (without the Authorization header if login is off): curl -H \"Authorization: Bearer $YOUR_TOKEN\" -H 'Content-Type: application/json' --data-binary @spec.yaml '"+t.base+"/_mocker/api/import'",
		schema(`"content": {"type": "string", "description": "The whole file."}, "existing": {"enum": ["replace", "copy"], "description": "What to do when the project name is taken: replace deletes its current endpoints, copy adds name-2. Left out: fail."}`, "content"), replaces, t.importMocks)
	tool(s, "list_requests", "List recent calls to a project's mocks, newest first, including calls that matched no project. Unanswered calls say why. Keeps the last 300 in memory.",
		schema(projectProp+`, "unanswered_only": {"type": "boolean", "description": "Only calls no mock answered."}, "limit": {"type": "integer", "minimum": 1, "maximum": 300, "default": 20}`, "project"), readOnly, t.listRequests)
	tool(s, "get_request", "Get one call from list_requests in full: every response rule that was checked and why it failed, the body and the headers.",
		schema(`"id": {"type": "integer"}`, "id"), readOnly, t.getRequest)
	tool(s, "clear_requests", "Empty a project's request log, for example before a test run.",
		schema(projectProp, "project"), replaces, t.clearRequests)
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
				err = badRequest{"Invalid arguments: " + err.Error()}
			} else {
				out, err = fn(ctx, in)
			}
			if err != nil {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: toolError(name, err)}}}, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: indent(out)}}}, nil
		})
}

func strict(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func indent(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return strings.TrimSpace(b.String())
}

func toolError(name string, err error) string {
	var bad badRequest
	var clash conflict
	switch {
	case errors.As(err, &bad):
		return bad.message
	case errors.As(err, &clash):
		return clash.Error() + ` Set existing to "replace" or "copy".`
	}
	log.Printf("mcp %s: %v", name, err)
	return "Something went wrong on the Mocker server. Its log has the details."
}

func (t toolbox) url(p mocks.Project) string { return t.base + "/" + p.Name }

func (t toolbox) project(ctx context.Context, name string) (mocks.Project, error) {
	all, err := t.store.Projects(ctx)
	if err != nil {
		return mocks.Project{}, err
	}
	var names []string
	for _, p := range slices.Backward(all) { // the newest wins, as in routing
		if p.Name == name {
			return p, nil
		}
		names = append(names, p.Name)
	}
	if len(names) == 0 {
		return mocks.Project{}, badRequest{"There are no projects yet. put_endpoint and import_mocks create them."}
	}
	return mocks.Project{}, badRequest{fmt.Sprintf("There is no project %q. Projects: %s.", name, strings.Join(names, ", "))}
}

type endpointArgs struct {
	Project string `json:"project"`
	Method  string `json:"method"`
	Path    string `json:"path"`
}

// endpoint finds an endpoint by method and path; parameter names don't matter.
func (t toolbox) endpoint(ctx context.Context, in endpointArgs) (mocks.Project, mocks.Endpoint, error) {
	want := normalizeEndpoint(mocks.Endpoint{Method: in.Method, Path: in.Path})
	p, err := t.project(ctx, in.Project)
	if err != nil {
		return p, want, err
	}
	all, err := t.store.Endpoints(ctx, p.ID)
	if err != nil {
		return p, want, err
	}
	for _, e := range slices.Backward(all) {
		if e.Method == want.Method && shape(e.Path) == shape(want.Path) {
			return p, e, nil
		}
	}
	return p, want, badRequest{fmt.Sprintf("%s has no endpoint %s %s. list_mocks shows what it has.", p.Name, want.Method, want.Path)}
}

func summary(p mocks.Response) string {
	when := "any request"
	if !p.CatchAll() {
		var parts []string
		for _, c := range p.Conditions {
			parts = append(parts, strings.TrimSpace(fmt.Sprintf("%s %s %s %s", c.Source, c.Name, c.Op, c.Value)))
		}
		if p.MatchMode != mocks.MatchAny {
			parts = append(parts, "body rule "+string(p.MatchMode))
		}
		when = strings.Join(parts, " and ")
	}
	return fmt.Sprintf("%d %s: %s", p.Status, p.Name, when)
}

type endpointLine struct {
	Method    string   `json:"method"`
	Path      string   `json:"path"`
	Responses []string `json:"responses"`
}

type projectLine struct {
	Name      string         `json:"name"`
	URL       string         `json:"url"`
	CORS      bool           `json:"cors"`
	Endpoints int            `json:"endpointCount"`
	List      []endpointLine `json:"endpoints,omitempty"`
	Note      string         `json:"note,omitempty"`
}

func (t toolbox) listMocks(ctx context.Context, in struct{ Project, Search string }) (any, error) {
	if in.Project != "" {
		p, err := t.project(ctx, in.Project)
		if err != nil {
			return nil, err
		}
		return t.describe(ctx, p, in.Search, maxListed)
	}
	projects, err := t.store.Projects(ctx)
	if err != nil {
		return nil, err
	}
	all, err := t.store.AllEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	count := map[int]int{}
	for _, e := range all {
		count[e.ProjectID]++
	}
	out := []projectLine{}
	for _, p := range projects {
		out = append(out, projectLine{Name: p.Name, URL: t.url(p), CORS: p.CORS, Endpoints: count[p.ID]})
	}
	return map[string]any{"projects": out}, nil
}

// describe lists a project's endpoints with a line per response.
func (t toolbox) describe(ctx context.Context, p mocks.Project, search string, limit int) (projectLine, error) {
	out := projectLine{Name: p.Name, URL: t.url(p), CORS: p.CORS}
	endpoints, err := t.store.Endpoints(ctx, p.ID)
	if err != nil {
		return out, err
	}
	responses, err := t.store.AllResponses(ctx)
	if err != nil {
		return out, err
	}
	lines := map[int][]string{}
	for _, r := range responses {
		lines[r.EndpointID] = append(lines[r.EndpointID], summary(r))
	}
	out.Endpoints = len(endpoints)
	for _, e := range endpoints {
		if !strings.Contains(strings.ToLower(e.Method+" "+e.Path), strings.ToLower(search)) {
			continue
		}
		if len(out.List) == limit {
			out.Note = fmt.Sprintf("Only the first %d endpoints are shown. Use list_mocks with search to find others.", limit)
			break
		}
		out.List = append(out.List, endpointLine{e.Method, e.Path, append([]string{}, lines[e.ID]...)})
	}
	return out, nil
}

// responseView shows JSON as JSON instead of as an escaped string.
// readResponse takes both, so what is shown can be sent back.
type responseView struct {
	bundle.Response
	MatchBody any `json:"matchBody"`
	Body      any `json:"body"`
}

func view(r bundle.Response) responseView {
	v := responseView{r, r.MatchBody, r.Body}
	if r.MatchMode != mocks.MatchAny {
		v.MatchBody = jsonOrText(r.MatchBody)
	}
	if router.IsJSON(r.ContentType) {
		v.Body = jsonOrText(r.Body)
	}
	return v
}

func jsonOrText(s string) any {
	if t := strings.TrimSpace(s); t != "" && (t[0] == '{' || t[0] == '[') && json.Valid([]byte(t)) {
		return json.RawMessage(t)
	}
	return s
}

func views(list []bundle.Response) []responseView {
	out := []responseView{}
	for _, r := range list {
		out = append(out, view(r))
	}
	return out
}

type endpointResult struct {
	URL       string         `json:"url"`
	Project   string         `json:"project"`
	Method    string         `json:"method"`
	Path      string         `json:"path"`
	Responses []responseView `json:"responses"`
	Warning   string         `json:"warning,omitempty"`
}

func (t toolbox) getMock(ctx context.Context, in endpointArgs) (any, error) {
	p, e, err := t.endpoint(ctx, in)
	if err != nil {
		return nil, err
	}
	responses, err := t.store.Responses(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	out := endpointResult{URL: t.url(p) + e.Path, Project: p.Name, Method: e.Method, Path: e.Path, Responses: []responseView{}}
	for _, r := range responses {
		out.Responses = append(out.Responses, view(bundle.FromMock(r)))
	}
	return out, nil
}

// readResponse accepts bodies as JSON values too, which is what agents tend to
// send, and rejects misspelt fields instead of ignoring them. Fields that are
// left out keep the value they have in base.
func readResponse(raw json.RawMessage, base bundle.Response) (bundle.Response, error) {
	var r bundle.Response
	var f map[string]json.RawMessage
	if err := json.Unmarshal(raw, &f); err != nil {
		return r, errors.New("must be an object")
	}
	for k, v := range f {
		switch k {
		case "body", "matchBody":
			if v[0] != '"' {
				var pretty bytes.Buffer
				if err := json.Indent(&pretty, v, "", "  "); err != nil {
					return r, err
				}
				f[k], _ = json.Marshal(pretty.String())
			}
		case "conditions":
			var c []mocks.Condition
			if err := strict(v, &c); err != nil {
				return r, fmt.Errorf("conditions: %w", err)
			}
		case "headers":
			var h []mocks.Header
			if err := strict(v, &h); err != nil {
				return r, fmt.Errorf("headers: %w", err)
			}
		case "name", "matchMode", "status", "contentType", "template", "delayMs":
		default:
			return r, fmt.Errorf("unknown field %q", k)
		}
	}
	old, err := json.Marshal(base)
	if err != nil {
		return r, err
	}
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal(old, &all); err != nil {
		return r, err
	}
	maps.Copy(all, f)
	merged, err := json.Marshal(all)
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(merged, &r)
}

func blankResponse() bundle.Response {
	r := bundle.FromMock(mocks.Default())
	r.Name = ""
	return r
}

// hidden warns about responses that can never be sent.
func hidden(rows []mocks.Response) string {
	for i, p := range rows {
		if p.CatchAll() && i < len(rows)-1 {
			return fmt.Sprintf("Response %d matches every request, so the ones after it are never sent.", i+1)
		}
	}
	return ""
}

func (t toolbox) putMock(ctx context.Context, in struct {
	endpointArgs
	Responses []json.RawMessage `json:"responses"`
}) (any, error) {
	e := normalizeEndpoint(mocks.Endpoint{Method: in.Method, Path: in.Path})
	if f := validateEndpoint(e, nil); len(f) > 0 {
		return nil, badRequest{listProblems("", f)}
	}
	responses := []bundle.Response{}
	if in.Responses == nil {
		responses = append(responses, bundle.FromMock(mocks.Default()))
	}
	var rows []mocks.Response
	for i, raw := range in.Responses {
		where := fmt.Sprintf("Response %d, ", i+1)
		r, err := readResponse(raw, blankResponse())
		if err != nil {
			return nil, badRequest{where + err.Error()}
		}
		if f := validateResponse(r.Mock(), e.Path); len(f) > 0 {
			return nil, badRequest{listProblems(where, f)}
		}
		rows = append(rows, r.Mock())
		responses = append(responses, r)
	}

	all, err := t.store.Projects(ctx)
	if err != nil {
		return nil, err
	}
	var p mocks.Project
	if slices.ContainsFunc(all, func(x mocks.Project) bool { return x.Name == in.Project }) {
		if p, err = t.project(ctx, in.Project); err != nil {
			return nil, err
		}
	} else if p, err = t.addProject(ctx, in.Project, false, all); err != nil {
		return nil, err
	}

	e.ProjectID = p.ID
	if _, found, err := t.endpoint(ctx, in.endpointArgs); err == nil {
		e.ID = found.ID
	}
	if err := t.store.PutEndpoint(ctx, e, bundle.Endpoint{Responses: responses}.Mocks()); err != nil {
		return nil, err
	}
	if err := t.goLive(ctx); err != nil {
		return nil, err
	}
	return endpointResult{URL: t.url(p) + e.Path, Project: p.Name, Method: e.Method, Path: e.Path, Responses: views(responses), Warning: hidden(rows)}, nil
}

// named finds a response by name. ok is false when there is none.
func named(rows []mocks.Response, name string) (found mocks.Response, ok bool, err error) {
	for _, p := range rows {
		if p.Name != name {
			continue
		}
		if ok {
			return found, true, badRequest{fmt.Sprintf("Several responses are called %q. Use put_endpoint to replace them all.", name)}
		}
		found, ok = p, true
	}
	return found, ok, nil
}

type orderResult struct {
	URL     string        `json:"url"`
	Result  string        `json:"result"`
	Saved   *responseView `json:"response,omitempty"`
	Order   []string      `json:"checkedInOrder"`
	Warning string        `json:"warning,omitempty"`
}

func (t toolbox) order(ctx context.Context, p mocks.Project, e mocks.Endpoint, result string) (orderResult, error) {
	out := orderResult{URL: t.url(p) + e.Path, Result: result, Order: []string{}}
	rows, err := t.store.Responses(ctx, e.ID)
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		out.Order = append(out.Order, summary(r))
	}
	out.Warning = hidden(rows)
	return out, t.goLive(ctx)
}

func (t toolbox) putResponse(ctx context.Context, in struct {
	endpointArgs
	Response json.RawMessage `json:"response"`
	Position int             `json:"position"`
}) (any, error) {
	p, e, err := t.endpoint(ctx, in.endpointArgs)
	if err != nil {
		return nil, err
	}
	var key struct{ Name string }
	if err := json.Unmarshal(in.Response, &key); err != nil {
		return nil, badRequest{"response must be an object with a name."}
	}
	key.Name = strings.TrimSpace(key.Name)
	if key.Name == "" {
		return nil, badRequest{"response needs a name. It decides which response is changed."}
	}
	if in.Position < 0 {
		return nil, badRequest{"position starts at 1."}
	}
	rows, err := t.store.Responses(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	old, exists, err := named(rows, key.Name)
	if err != nil {
		return nil, err
	}
	base := blankResponse()
	if exists {
		base = bundle.FromMock(old)
	}
	resp, err := readResponse(in.Response, base)
	if err != nil {
		return nil, badRequest{"response: " + err.Error()}
	}
	resp.Name = key.Name
	row := resp.Mock()
	if f := validateResponse(row, e.Path); len(f) > 0 {
		return nil, badRequest{listProblems("response, ", f)}
	}

	row.ID, row.EndpointID, row.Position = old.ID, e.ID, old.Position
	result := "changed " + key.Name
	if exists {
		err = t.store.SaveResponse(ctx, row)
	} else {
		result = "added " + key.Name
		row.ID, err = t.store.AddResponse(ctx, row)
	}
	if err != nil {
		return nil, err
	}
	if in.Position > 0 {
		var ids []int
		for _, r := range rows {
			if r.ID != row.ID {
				ids = append(ids, r.ID)
			}
		}
		if err := t.store.Arrange(ctx, e.ID, slices.Insert(ids, min(in.Position-1, len(ids)), row.ID)); err != nil {
			return nil, err
		}
	}
	out, err := t.order(ctx, p, e, result)
	saved := view(resp)
	out.Saved = &saved
	return out, err
}

func (t toolbox) deleteResponse(ctx context.Context, in struct {
	endpointArgs
	Name string `json:"name"`
}) (any, error) {
	p, e, err := t.endpoint(ctx, in.endpointArgs)
	if err != nil {
		return nil, err
	}
	rows, err := t.store.Responses(ctx, e.ID)
	if err != nil {
		return nil, err
	}
	old, ok, err := named(rows, in.Name)
	if err != nil {
		return nil, err
	}
	if !ok {
		var names []string
		for _, r := range rows {
			names = append(names, r.Name)
		}
		return nil, badRequest{fmt.Sprintf("There is no response %q. Responses: %s.", in.Name, strings.Join(names, ", "))}
	}
	if err := t.store.RemoveResponse(ctx, old.ID); err != nil {
		return nil, err
	}
	return t.order(ctx, p, e, "deleted "+old.Name)
}

func listProblems(where string, f fields) string {
	var out []string
	for k, v := range f {
		out = append(out, where+k+": "+v)
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

func (t toolbox) goLive(ctx context.Context) error {
	return t.reload(context.WithoutCancel(ctx))
}

func (t toolbox) addProject(ctx context.Context, name string, cors bool, all []mocks.Project) (mocks.Project, error) {
	if f := validateProject(name, 0, all); len(f) > 0 {
		return mocks.Project{}, badRequest{listProblems("", fields{"project": f["name"]})}
	}
	p := mocks.Project{Name: name, CORS: cors}
	var err error
	p.ID, err = t.store.AddProject(ctx, p)
	return p, err
}

func (t toolbox) deleteMock(ctx context.Context, in endpointArgs) (any, error) {
	p, e, err := t.endpoint(ctx, in)
	if err != nil {
		return nil, err
	}
	if err := t.store.RemoveEndpoint(ctx, e.ID); err != nil {
		return nil, err
	}
	return map[string]string{"deleted": e.Method + " " + e.Path, "project": p.Name}, t.goLive(ctx)
}

func (t toolbox) setProject(ctx context.Context, in struct {
	Project string `json:"project"`
	CORS    *bool  `json:"cors"`
}) (any, error) {
	all, err := t.store.Projects(ctx)
	if err != nil {
		return nil, err
	}
	var p mocks.Project
	if slices.ContainsFunc(all, func(x mocks.Project) bool { return x.Name == in.Project }) {
		if p, err = t.project(ctx, in.Project); err == nil && in.CORS != nil {
			p.CORS = *in.CORS
			err = t.store.SaveProject(ctx, p)
		}
	} else {
		p, err = t.addProject(ctx, in.Project, in.CORS != nil && *in.CORS, all)
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"name": p.Name, "url": t.url(p), "cors": p.CORS}, t.goLive(ctx)
}

func (t toolbox) importMocks(ctx context.Context, in struct{ Content, Existing string }) (any, error) {
	res, err := t.importRaw(ctx, []byte(in.Content), in.Existing)
	if err != nil {
		return nil, err
	}
	var out struct {
		Projects []projectLine `json:"projects"`
		Notes    []string      `json:"notes,omitempty"`
	}
	out.Notes = res.Notes
	for _, p := range res.Projects {
		d, err := t.describe(ctx, mocks.Project{ID: p.ID, Name: p.Name, CORS: p.CORS}, "", maxImported)
		if err != nil {
			return nil, err
		}
		out.Projects = append(out.Projects, d)
	}
	return out, t.goLive(ctx)
}

// requestLine is a logged call, with the reason up front when it failed.
type requestLine struct {
	ID       int64  `json:"id"`
	Time     string `json:"time"`
	Method   string `json:"method"`
	Path     string `json:"path"`
	Query    string `json:"query,omitempty"`
	Status   int    `json:"status"`
	Outcome  string `json:"outcome"`
	Why      string `json:"why,omitempty"`
	Response string `json:"answeredBy,omitempty"`
}

func answered(e reqlog.Summary) bool {
	return e.Outcome == reqlog.Matched || e.Outcome == reqlog.Preflight
}

func (t toolbox) requestLine(s reqlog.Summary) requestLine {
	out := requestLine{s.ID, s.Time.Format("2006-01-02T15:04:05.000Z07:00"), s.Method, s.Path, s.Query, s.Status, s.Outcome, "", s.Response}
	if answered(s) {
		return out
	}
	e, _ := t.log.Get(s.ID)
	out.Why = e.Message
	const most = 3
	var why []string
	for i, c := range e.Checks {
		if i == most {
			why = append(why, fmt.Sprintf("%d more rules failed, see get_request", len(e.Checks)-most))
			break
		}
		why = append(why, c.Name+": "+c.Reason)
	}
	if len(why) > 0 {
		out.Why = strings.Join(why, "\n")
	}
	return out
}

func (t toolbox) listRequests(ctx context.Context, in struct {
	Project    string `json:"project"`
	Unanswered bool   `json:"unanswered_only"`
	Limit      int    `json:"limit"`
}) (any, error) {
	p, err := t.project(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	if in.Limit <= 0 {
		in.Limit = 20
	}
	out := []requestLine{}
	for _, e := range t.log.List(p.ID) {
		if in.Unanswered && answered(e) {
			continue
		}
		if len(out) == in.Limit {
			break
		}
		out = append(out, t.requestLine(e))
	}
	return map[string]any{"requests": out}, nil
}

func (t toolbox) getRequest(_ context.Context, in struct{ ID int64 }) (any, error) {
	e, ok := t.log.Get(in.ID)
	if !ok {
		return nil, badRequest{"This request is no longer in the log. list_requests shows the current ones."}
	}
	type check struct {
		Response string `json:"response"`
		Matched  bool   `json:"matched"`
		Reason   string `json:"reason,omitempty"`
	}
	out := struct {
		requestLine
		Checks    []check  `json:"rulesChecked"`
		Body      any      `json:"body"`
		Truncated bool     `json:"bodyTruncated,omitempty"`
		Binary    bool     `json:"bodyIsBinary,omitempty"`
		Headers   []string `json:"headers"`
	}{t.requestLine(e.Summary), []check{}, jsonOrText(e.Body), e.Truncated, e.Binary, []string{}}
	for _, c := range e.Checks {
		out.Checks = append(out.Checks, check{c.Name, c.Matched, c.Reason})
	}
	for _, h := range e.Headers {
		out.Headers = append(out.Headers, h.Name+": "+h.Value)
	}
	return out, nil
}

func (t toolbox) clearRequests(ctx context.Context, in struct{ Project string }) (any, error) {
	p, err := t.project(ctx, in.Project)
	if err != nil {
		return nil, err
	}
	t.log.Clear(p.ID)
	return map[string]string{"cleared": p.Name}, nil
}
