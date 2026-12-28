package router

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	mathrand "math/rand/v2"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jootd/mocker/mocks"
)

// Placeholders look like {{path.id}} or, with a fallback, {{query.page|1}}.
var placeholder = regexp.MustCompile(`\{\{([^{}\n]*)\}\}`)

const maxRandom = 1_000_000_000_000_000

type expr struct {
	kind     string // path, query, header, body, method, uuid, now, timestamp, randomInt
	arg      string
	min, max int64
	fallback *string
}

func parseExpr(src string) (expr, error) {
	var e expr
	name, fallback, ok := strings.Cut(src, "|")
	name = strings.TrimSpace(name)
	if ok {
		fallback = strings.TrimSpace(fallback)
		e.fallback = &fallback
	}

	if kind, arg, ok := strings.Cut(name, "."); ok && arg != "" {
		switch kind {
		case "path", "query", "header", "body":
			e.kind, e.arg = kind, arg
			return e, nil
		}
	}
	switch name {
	case "body", "method", "uuid", "now", "timestamp":
		e.kind = name
		return e, nil
	}
	if f := strings.Fields(name); len(f) == 3 && f[0] == "randomInt" {
		lo, err1 := strconv.ParseInt(f[1], 10, 64)
		hi, err2 := strconv.ParseInt(f[2], 10, 64)
		if err1 == nil && err2 == nil && lo <= hi && lo >= -maxRandom && hi <= maxRandom {
			e.kind, e.min, e.max = "randomInt", lo, hi
			return e, nil
		}
		return e, errors.New("randomInt needs a lower and an upper whole number, like {{randomInt 1 100}}")
	}
	return e, fmt.Errorf("unknown placeholder {{%s}}", strings.TrimSpace(src))
}

// text marks a value that came as plain text, so its JSON type is a guess.
type text string

// value returns nil, false when the request has no such value.
func (e *expr) value(f *facts) (any, bool) {
	switch e.kind {
	case "path":
		v, ok := f.params[e.arg]
		return text(v), ok
	case "query", "header":
		if vs := f.values(mocks.Source(e.kind), e.arg); len(vs) > 0 {
			return text(vs[0]), true
		}
	case "body":
		return lookup(f.parsedBody(), e.arg)
	case "method":
		return text(f.method), true
	case "uuid":
		return newUUID(), true
	case "now":
		return time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), true
	case "timestamp":
		return json.Number(strconv.FormatInt(time.Now().Unix(), 10)), true
	case "randomInt":
		return json.Number(strconv.FormatInt(e.min+mathrand.Int64N(e.max-e.min+1), 10)), true
	}
	return nil, false
}

// noBody stands for a body that could not be parsed.
type noBody struct{}

// parsedBody decodes a JSON or form body; other text is kept as it is.
func (f *facts) parsedBody() any {
	if f.parsed != nil {
		return f.parsed
	}
	f.parsed = noBody{}
	if v, err := ParseJSON(f.body); err == nil {
		if v != nil {
			f.parsed = v
		}
	} else if strings.HasPrefix(f.header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		if form, err := url.ParseQuery(string(f.body)); err == nil {
			fields := map[string]any{}
			for k, vs := range form {
				fields[k] = text(vs[0])
			}
			f.parsed = fields
		}
	} else if len(f.body) > 0 {
		f.parsed = string(f.body)
	}
	return f.parsed
}

func lookup(v any, path string) (any, bool) {
	if path != "" {
		for _, key := range strings.Split(path, ".") {
			switch t := v.(type) {
			case map[string]any:
				next, ok := t[key]
				if !ok {
					return nil, false
				}
				v = next
			case []any:
				i, err := strconv.Atoi(key)
				if err != nil || i < 0 || i >= len(t) {
					return nil, false
				}
				v = t[i]
			default:
				return nil, false
			}
		}
	}
	_, none := v.(noBody)
	return v, !none
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

type piece struct {
	literal  string
	expr     *expr // follows the literal
	inString bool  // the placeholder sits inside a JSON string
}

type format int

const (
	plainFormat format = iota
	jsonFormat
	markupFormat
)

func formatOf(contentType string) format {
	t := strings.ToLower(contentType)
	switch {
	case IsJSON(contentType):
		return jsonFormat
	// Without a type, browsers may guess HTML.
	case t == "", strings.Contains(t, "html"), strings.Contains(t, "xml"):
		return markupFormat
	}
	return plainFormat
}

// IsJSON covers application/json and +json types, but not line-based formats
// such as x-ndjson, whose body is not one JSON document.
func IsJSON(contentType string) bool {
	t, _, _ := strings.Cut(strings.ToLower(contentType), ";")
	t = strings.TrimSpace(t)
	return strings.HasSuffix(t, "/json") || strings.HasSuffix(t, "+json")
}

// Template is a parsed body or header value.
type Template struct {
	pieces []piece
	tail   string
	format format
}

func ParseTemplate(src, contentType string) (*Template, error) {
	return parseTemplate(src, formatOf(contentType))
}

func parseTemplate(src string, format format) (*Template, error) {
	t := &Template{format: format}
	inString, escaped := false, false
	pos := 0
	for _, m := range placeholder.FindAllStringSubmatchIndex(src, -1) {
		literal := src[pos:m[0]]
		for i := 0; i < len(literal); i++ {
			switch {
			case escaped:
				escaped = false
			case inString && literal[i] == '\\':
				escaped = true
			case literal[i] == '"':
				inString = !inString
			}
		}
		e, err := parseExpr(src[m[2]:m[3]])
		if err != nil {
			return nil, err
		}
		t.pieces = append(t.pieces, piece{literal: literal, expr: &e, inString: inString})
		pos = m[1]
	}
	t.tail = src[pos:]
	return t, nil
}

// Sample fills every placeholder with 0, which is valid both as a JSON value
// and inside a string, so the rest can be checked.
func (t *Template) Sample() string {
	var b strings.Builder
	for _, p := range t.pieces {
		b.WriteString(p.literal + "0")
	}
	return b.String() + t.tail
}

// PathParams lists the path parameters the template uses.
func (t *Template) PathParams() []string {
	var names []string
	for _, p := range t.pieces {
		if p.expr.kind == "path" {
			names = append(names, p.expr.arg)
		}
	}
	return names
}

func (t *Template) render(f *facts) string {
	var b strings.Builder
	for _, p := range t.pieces {
		b.WriteString(p.literal)
		v, ok := p.expr.value(f)
		if !ok && p.expr.fallback != nil {
			v, ok = text(*p.expr.fallback), true
		}
		switch {
		case t.format == jsonFormat && !p.inString:
			b.WriteString(jsonValue(v, ok))
		case !ok:
		case t.format == jsonFormat:
			quoted := encodeJSON(plainText(v))
			b.WriteString(quoted[1 : len(quoted)-1])
		case t.format == markupFormat:
			// Keeps a crafted link from running scripts next to the admin UI.
			b.WriteString(html.EscapeString(plainText(v)))
		default:
			b.WriteString(plainText(v))
		}
	}
	b.WriteString(t.tail)
	return b.String()
}

// jsonValue writes v as a JSON value. Text that reads as a number, true, false
// or null becomes one, so {"id": {{path.id}}} gives a number for /users/42.
func jsonValue(v any, ok bool) string {
	if !ok {
		return "null"
	}
	if s, isText := v.(text); isText {
		switch parsed, err := ParseJSON([]byte(s)); parsed.(type) {
		case json.Number, bool, nil:
			if err == nil {
				return strings.TrimSpace(string(s))
			}
		}
		return encodeJSON(string(s))
	}
	return encodeJSON(v)
}

func plainText(v any) string {
	switch s := v.(type) {
	case text:
		return string(s)
	case string:
		return s
	}
	return encodeJSON(v)
}

func encodeJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

// ResponseTemplates parses a response's body and header values. The body comes first.
func ResponseTemplates(p mocks.Response) ([]*Template, error) {
	body, err := ParseTemplate(p.Body, p.ContentType)
	if err != nil {
		return nil, err
	}
	out := []*Template{body}
	for _, h := range p.Headers {
		t, err := parseTemplate(h.Value, plainFormat)
		if err != nil {
			return nil, fmt.Errorf("header %s: %w", h.Name, err)
		}
		out = append(out, t)
	}
	return out, nil
}

// render returns the response with its placeholders filled in.
func (r *rule) render(f *facts) *mocks.Response {
	if r.templates == nil {
		return &r.response
	}
	p := r.response
	p.Body = r.templates[0].render(f)
	p.Headers = make([]mocks.Header, len(r.response.Headers))
	for i, h := range r.response.Headers {
		p.Headers[i] = mocks.Header{Name: h.Name, Value: r.templates[i+1].render(f)}
	}
	return &p
}
