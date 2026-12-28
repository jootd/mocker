package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/reqlog"
)

// facts is what conditions can look at.
type facts struct {
	query  url.Values
	header http.Header
	host   string
	params map[string]string
	method string
	body   []byte
	parsed any // set by parsedBody
}

func (f *facts) values(source mocks.Source, name string) []string {
	switch source {
	case mocks.SourceQuery:
		return f.query[name]
	case mocks.SourceHeader:
		// net/http moves Host out of the header map.
		if strings.EqualFold(name, "Host") {
			return []string{f.host}
		}
		return f.header.Values(name)
	case mocks.SourcePath:
		if v, ok := f.params[name]; ok {
			return []string{v}
		}
	}
	return nil
}

// bodyField reads a field of a JSON or form body. A list offers its items, so
// a condition can look for one of them.
func (f *facts) bodyField(name string) (values []any, present bool) {
	v, ok := lookup(f.parsedBody(), name)
	if !ok {
		return nil, false
	}
	if list, isList := v.([]any); isList {
		return list, true
	}
	return []any{v}, true
}

// equalsValue compares as text, except that 25 and 25.0 are the same number.
func equalsValue(got any, want string) bool {
	if n, ok := got.(json.Number); ok {
		if w, err := ParseJSON([]byte(want)); err == nil {
			if m, ok := w.(json.Number); ok {
				return numberEqual(n, m)
			}
		}
	}
	return plainText(got) == want
}

type condition struct {
	mocks.Condition
	regex *regexp.Regexp
}

func newConditions(saved []mocks.Condition) ([]condition, error) {
	out := make([]condition, 0, len(saved))
	for _, c := range saved {
		cond := condition{Condition: c}
		if c.Op == mocks.OpRegex {
			re, err := regexp.Compile(c.Value)
			if err != nil {
				return nil, err
			}
			cond.regex = re
		}
		out = append(out, cond)
	}
	return out, nil
}

var sourceLabels = map[mocks.Source]string{
	mocks.SourceQuery: "Query", mocks.SourceHeader: "Header", mocks.SourcePath: "Path value", mocks.SourceBody: "Body field",
}

// check returns why the condition fails, or "". With repeated query parameters
// or headers, or a list in the body, one matching value is enough.
func (c *condition) check(f *facts) string {
	var values []string
	var fields []any
	var present bool
	if c.Source == mocks.SourceBody {
		fields, present = f.bodyField(c.Name)
		for _, v := range fields {
			values = append(values, plainText(v))
		}
	} else {
		values = f.values(c.Source, c.Name)
		present = len(values) > 0
	}
	label := sourceLabels[c.Source] + " " + c.Name

	if c.Op == mocks.OpAbsent {
		if present {
			return label + " is present, expected none."
		}
		return ""
	}
	if !present {
		if c.Source == mocks.SourceBody {
			switch f.parsedBody().(type) {
			case noBody:
				return label + " is missing: the request has no body."
			case string:
				return label + " is missing: the body is not JSON or a form."
			}
		}
		return label + " is missing."
	}

	var ok func(string) bool
	var expected string
	switch c.Op {
	case mocks.OpPresent:
		return ""
	case mocks.OpEquals:
		ok, expected = func(v string) bool { return v == c.Value }, fmt.Sprintf("expected %q", c.Value)
	case mocks.OpContains:
		ok, expected = func(v string) bool { return strings.Contains(v, c.Value) }, fmt.Sprintf("expected it to contain %q", c.Value)
	case mocks.OpRegex:
		ok, expected = c.regex.MatchString, "expected it to match "+c.Value
	}
	if c.Source == mocks.SourceBody && c.Op == mocks.OpEquals {
		if slices.ContainsFunc(fields, func(v any) bool { return equalsValue(v, c.Value) }) {
			return ""
		}
	} else if slices.ContainsFunc(values, ok) {
		return ""
	}
	// The reason ends up in the log, which must not show credentials.
	if c.Source == mocks.SourceHeader && reqlog.Sensitive(c.Name) {
		return label + " has a different value than expected."
	}
	return fmt.Sprintf("%s is %s, %s.", label, short(strings.Join(values, ", ")), expected)
}

// check returns why the rule does not match, or "" when it does.
func (r *rule) check(f *facts) string {
	for i := range r.conditions {
		if reason := r.conditions[i].check(f); reason != "" {
			return reason
		}
	}
	if !r.match(f.body) {
		return explain(r.response, f.body)
	}
	return ""
}

// PathParams lists the parameter names in an endpoint path.
func PathParams(path string) []string {
	var names []string
	for _, s := range splitPath(path) {
		if IsParam(s) {
			names = append(names, s[1:len(s)-1])
		}
	}
	return names
}

func (r *route) params(urlPath string) map[string]string {
	out := map[string]string{}
	for i, v := range splitPath(urlPath) {
		if s := r.segments[i]; s.param {
			out[s.text[1:len(s.text)-1]] = v
		}
	}
	return out
}
