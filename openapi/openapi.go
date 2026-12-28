// Package openapi turns an OpenAPI 3.x or Swagger 2.0 document into mocks.
package openapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jootd/mocker/bundle"
	"github.com/jootd/mocker/mocks"
)

// ErrNotOpenAPI means the file parsed, but is something else.
var ErrNotOpenAPI = errors.New("not an OpenAPI document")

var methods = []string{"get", "post", "put", "patch", "delete", "head", "options"}

// Convert returns a project and notes on what could not be carried over.
func Convert(raw []byte) (bundle.Project, []string, error) {
	var project bundle.Project
	root, err := decode(raw)
	if err != nil {
		return project, nil, err
	}
	switch version := getString(root, "openapi") + scalar(get(root, "swagger")); {
	case strings.HasPrefix(version, "3."), version == "2.0", version == "2":
	case version != "":
		return project, nil, fmt.Errorf("OpenAPI version %s is not supported, use 2.0 or 3.x", version)
	default:
		return project, nil, ErrNotOpenAPI
	}

	c := &converter{doc: &document{root: root, external: map[string]bool{}}}
	project.Name = slug(getString(root, "info", "title"))
	project.Endpoints = []bundle.Endpoint{}
	paths := get(root, "paths")
	for _, p := range keys(paths) {
		if !strings.HasPrefix(p, "/") {
			continue // x- extensions
		}
		path, params, err := convertPath(p)
		if err != nil {
			c.note("Skipped %s: %s", p, err)
			continue
		}
		item := c.doc.deref(get(paths, p))
		for _, m := range methods {
			if op, ok := c.doc.deref(get(item, m)).(*object); ok {
				project.Endpoints = append(project.Endpoints, bundle.Endpoint{
					Method: strings.ToUpper(m), Path: path, Responses: c.responses(op, params),
				})
			}
		}
	}
	if n := len(c.doc.external); n > 0 {
		first := slices.Sorted(maps.Keys(c.doc.external))[0]
		c.note("%d references point to other files (such as %s) and were left empty. Bundle the spec into one file to include them.", n, first)
	}
	return project, c.notes, nil
}

type converter struct {
	doc   *document
	notes []string
}

func (c *converter) note(format string, args ...any) {
	c.notes = append(c.notes, fmt.Sprintf(format, args...))
}

func scalar(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case json.Number: // swagger: 2.0 without quotes
		return string(t)
	}
	return ""
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(title string) string {
	s := notSlug.ReplaceAllString(strings.ToLower(title), "-")
	if len(s) > 60 {
		s = s[:60]
	}
	if s = strings.Trim(s, "-"); s == "" {
		return "api"
	}
	return s
}

var notParam = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// convertPath renames parameters Mocker can't express, and returns their names.
func convertPath(p string) (string, []string, error) {
	p, _, _ = strings.Cut(p, "?")
	p, _, _ = strings.Cut(p, "#")
	var params []string
	parts := strings.Split(p, "/")
	for i, s := range parts {
		if !strings.ContainsAny(s, "{}") {
			continue
		}
		if s[0] != '{' || strings.Index(s, "}") != len(s)-1 {
			return "", nil, errors.New("a parameter shares its path segment with other text, which Mocker can't match")
		}
		name := notParam.ReplaceAllString(s[1:len(s)-1], "_")
		if name == "" || name[0] >= '0' && name[0] <= '9' || name[0] == '-' {
			name = "p" + name
		}
		base := name
		for n := 2; slices.Contains(params, name); n++ {
			name = fmt.Sprintf("%s%d", base, n)
		}
		params = append(params, name)
		parts[i] = "{" + name + "}"
	}
	return strings.Join(parts, "/"), params, nil
}

type reply struct {
	status int
	spec   any
}

// responses makes the first success the answer to every request. The others
// are sent when the client asks with "Prefer: code=404", as Prism does.
func (c *converter) responses(op *object, params []string) []bundle.Response {
	all := get(op, "responses")
	var replies []reply
	var fallback any
	for _, code := range keys(all) {
		spec := c.doc.deref(get(all, code))
		if code == "default" {
			fallback = spec
			continue
		}
		// 4XX covers a whole class.
		status, err := strconv.Atoi(strings.NewReplacer("X", "0", "x", "0").Replace(code))
		if err == nil && status >= 200 && status <= 599 &&
			!slices.ContainsFunc(replies, func(r reply) bool { return r.status == status }) {
			replies = append(replies, reply{status, spec})
		}
	}
	slices.SortStableFunc(replies, func(a, b reply) int { return a.status - b.status })

	// Many specs document only the errors. Those get a success too, unless the
	// point of the endpoint is that it's gone.
	main := slices.IndexFunc(replies, func(r reply) bool { return r.status < 400 || r.status == http.StatusGone })
	if main == -1 {
		replies = slices.Insert(replies, 0, reply{http.StatusOK, fallback})
		main = 0
	}

	out := make([]bundle.Response, 0, len(replies))
	for i, r := range replies {
		if i == main {
			continue
		}
		resp := c.response(op, r, nil)
		resp.Conditions = []mocks.Condition{{Source: mocks.SourceHeader, Name: "Prefer", Op: mocks.OpContains, Value: fmt.Sprintf("code=%d", r.status)}}
		out = append(out, resp)
	}
	return append(out, c.response(op, replies[main], params))
}

func (c *converter) response(op *object, r reply, params []string) bundle.Response {
	name := http.StatusText(r.status)
	if d := strings.TrimSpace(getString(r.spec, "description")); d != "" {
		name, _, _ = strings.Cut(d, "\n")
	}
	if short := []rune(name); len(short) > 60 {
		name = strings.TrimSpace(string(short[:59])) + "…"
	}
	p := bundle.FromMock(mocks.Default())
	p.Name, p.Status, p.Headers = name, r.status, c.headers(r.spec)
	p.ContentType, p.Body, p.Template = c.body(op, r.spec, params)
	return p
}

func (c *converter) headers(spec any) []mocks.Header {
	out := []mocks.Header{}
	declared := get(spec, "headers")
	for _, name := range keys(declared) {
		h := c.doc.deref(get(declared, name))
		v := get(h, "example")
		if v == nil {
			schema := get(h, "schema")
			if schema == nil {
				schema = h // Swagger 2.0 has the type on the header itself
			}
			v = c.doc.sample(schema)
		}
		value := ""
		switch t := v.(type) {
		case string:
			value = t
		case json.Number, bool:
			value = fmt.Sprint(t)
		}
		canonical := http.CanonicalHeaderKey(name)
		if value == "" || strings.ContainsAny(value, "\r\n") || strings.Contains(value, "{{") ||
			canonical == "Content-Type" || canonical == "Content-Length" || canonical == "Transfer-Encoding" {
			continue
		}
		out = append(out, mocks.Header{Name: name, Value: value})
	}
	return out
}

func isJSON(contentType string) bool {
	t, _, _ := strings.Cut(strings.ToLower(contentType), ";")
	t = strings.TrimSpace(t)
	return strings.HasSuffix(t, "/json") || strings.HasSuffix(t, "+json")
}

// pick prefers JSON among the types on offer.
func pick(types []string) string {
	if i := slices.IndexFunc(types, isJSON); i >= 0 {
		return types[i]
	}
	if len(types) > 0 {
		return types[0]
	}
	return ""
}

func (c *converter) body(op *object, spec any, params []string) (contentType, body string, template bool) {
	var example, schema any
	hasExample := false

	if content := get(spec, "content"); len(keys(content)) > 0 { // OpenAPI 3
		contentType = pick(keys(content))
		media := c.doc.deref(get(content, contentType))
		schema = get(media, "schema")
		if o, ok := media.(*object); ok {
			example, hasExample = o.values["example"]
		}
		if named := get(media, "examples"); !hasExample {
			for _, k := range keys(named) {
				if o, ok := c.doc.deref(get(named, k)).(*object); ok {
					if example, hasExample = o.values["value"]; hasExample {
						break
					}
				}
			}
		}
	} else { // Swagger 2.0
		schema = get(spec, "schema")
		examples := get(spec, "examples")
		if schema == nil && len(keys(examples)) == 0 {
			return "", "", true
		}
		types := keys(examples)
		if len(types) == 0 {
			produces, _ := get(op, "produces").([]any)
			if produces == nil {
				produces, _ = get(c.doc.root, "produces").([]any)
			}
			for _, t := range produces {
				types = append(types, scalar(t))
			}
		}
		contentType = pick(types)
		example = get(examples, contentType)
		hasExample = example != nil
	}

	if contentType == "" || strings.Contains(contentType, "*") {
		contentType = "application/json"
	}
	if !hasExample {
		example = c.doc.sample(schema)
	}
	text, isText := example.(string)
	if !isJSON(contentType) {
		if !isText && hasExample && example != nil {
			text = encode(example)
		}
		return contentType, text, !strings.Contains(text, "{{")
	}
	// Examples are often pasted in as a string of JSON.
	if isText {
		if t := strings.TrimSpace(text); strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
			if v, err := decode([]byte(t)); err == nil && json.Valid([]byte(t)) {
				example = v
			}
		}
	}
	if body = encode(example); strings.Contains(body, "{{") {
		return contentType, body, false // literal braces, not placeholders
	}
	if len(params) > 0 {
		body = encode(echo(example, params[len(params)-1]))
	}
	return contentType, body, true
}

// echo makes the answer to /pets/42 say it is pet 42.
func echo(example any, param string) any {
	o, ok := example.(*object)
	if !ok {
		return example
	}
	key := param
	if _, exists := o.values[key]; !exists {
		if key = "id"; !strings.HasSuffix(strings.ToLower(param), "id") {
			return example
		}
	}
	out := newObject()
	for _, k := range o.keys {
		v := o.values[k]
		if k == key {
			switch v.(type) {
			case string:
				v = "{{path." + param + "}}"
			case json.Number:
				v = placeholder("{{path." + param + "}}")
			}
		}
		out.set(k, v)
	}
	return out
}
