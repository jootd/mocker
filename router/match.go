package router

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/xeipuuv/gojsonschema"
)

// matcher reports whether a request body satisfies a rule.
type matcher func(body []byte) bool

func newMatcher(mode mocks.MatchMode, saved string) (matcher, error) {
	switch mode {
	case mocks.MatchAny:
		return func([]byte) bool { return true }, nil

	case mocks.MatchExact:
		want, err := ParseJSON([]byte(saved))
		if err != nil {
			text := normalizeNewlines(saved)
			return func(body []byte) bool { return normalizeNewlines(string(body)) == text }, nil
		}
		return func(body []byte) bool {
			got, err := ParseJSON(body)
			return err == nil && jsonEqual(want, got)
		}, nil

	case mocks.MatchContains:
		want, err := ParseJSON([]byte(saved))
		if err != nil {
			return nil, err
		}
		return func(body []byte) bool {
			got, err := ParseJSON(body)
			return err == nil && jsonContains(want, got)
		}, nil

	case mocks.MatchSchema:
		schema, err := CompileSchema(saved)
		if err != nil {
			return nil, err
		}
		return func(body []byte) bool {
			if _, err := ParseJSON(body); err != nil {
				return false
			}
			result, err := schema.Validate(gojsonschema.NewBytesLoader(body))
			return err == nil && result.Valid()
		}, nil
	}
	return nil, errors.New("unknown match rule")
}

// CompileSchema accepts self-contained schemas only: the library would
// otherwise fetch remote and file:// references from the server.
func CompileSchema(saved string) (*gojsonschema.Schema, error) {
	doc, err := ParseJSON([]byte(saved))
	if err != nil {
		return nil, err
	}
	if hasExternalRef(doc) {
		return nil, errors.New("only local references (#/...) are supported")
	}
	return gojsonschema.NewSchema(gojsonschema.NewStringLoader(saved))
}

func hasExternalRef(v any) bool {
	switch t := v.(type) {
	case map[string]any:
		for k, child := range t {
			if ref, ok := child.(string); ok && k == "$ref" && !strings.HasPrefix(ref, "#") {
				return true
			}
			if hasExternalRef(child) {
				return true
			}
		}
	case []any:
		for _, child := range t {
			if hasExternalRef(child) {
				return true
			}
		}
	}
	return false
}

// ParseJSON decodes exactly one JSON value, keeping numbers precise.
func ParseJSON(b []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("empty document")
		}
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected content after the JSON value")
	}
	return v, nil
}

func jsonEqual(a, b any) bool {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !jsonEqual(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !jsonEqual(x[i], y[i]) {
				return false
			}
		}
		return true
	case json.Number:
		y, ok := b.(json.Number)
		return ok && numberEqual(x, y)
	}
	return a == b
}

// jsonContains reports whether every field in want is present in got.
// For arrays, each wanted element must appear somewhere in got.
func jsonContains(want, got any) bool {
	switch x := want.(type) {
	case map[string]any:
		y, ok := got.(map[string]any)
		if !ok {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !jsonContains(v, w) {
				return false
			}
		}
		return true
	case []any:
		y, ok := got.([]any)
		if !ok {
			return false
		}
		for _, v := range x {
			found := false
			for _, w := range y {
				if jsonContains(v, w) {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
		return true
	}
	return jsonEqual(want, got)
}

// numberEqual treats 1 and 1.0 as equal without rounding large integers.
func numberEqual(a, b json.Number) bool {
	if a == b {
		return true
	}
	ai, aerr := a.Int64()
	bi, berr := b.Int64()
	if aerr == nil && berr == nil {
		return ai == bi
	}
	af, aerr := a.Float64()
	bf, berr := b.Float64()
	return aerr == nil && berr == nil && af == bf
}

func normalizeNewlines(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }
