package openapi

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
)

const (
	maxDepth  = 12
	maxValues = 3000 // per body: some specs would otherwise unfold for ever
)

type document struct {
	root any
	// Refs to other files, which can't be followed.
	external map[string]bool
}

// resolve follows local $refs. It returns the refs it went through.
func (d *document) resolve(v any) (any, []string) {
	var seen []string
	for {
		ref, ok := get(v, "$ref").(string)
		if !ok {
			return v, seen
		}
		if !strings.HasPrefix(ref, "#") {
			d.external[ref] = true
			return nil, seen
		}
		if slices.Contains(seen, ref) {
			return nil, seen
		}
		seen = append(seen, ref)
		v = d.root
		for _, part := range strings.Split(strings.TrimPrefix(strings.TrimPrefix(ref, "#"), "/"), "/") {
			if p, err := url.PathUnescape(part); err == nil {
				part = p
			}
			v = get(v, strings.NewReplacer("~1", "/", "~0", "~").Replace(part))
		}
	}
}

func (d *document) deref(v any) any {
	v, _ = d.resolve(v)
	return v
}

type sampler struct {
	doc    *document
	active []string // refs being expanded, to stop at recursion
	left   int
}

func (d *document) sample(schema any) any {
	s := &sampler{doc: d, left: maxValues}
	v, _ := s.value(schema, 0)
	return v
}

// value makes up a value for a schema. ok is false where recursion or the
// size limit cut it short.
func (s *sampler) value(schema any, depth int) (v any, ok bool) {
	if s.left--; s.left < 0 || depth > maxDepth {
		return nil, false
	}
	schema, refs := s.doc.resolve(schema)
	for _, r := range refs {
		if slices.Contains(s.active, r) {
			return nil, false
		}
	}
	s.active = append(s.active, refs...)
	defer func() { s.active = s.active[:len(s.active)-len(refs)] }()

	o, isObject := schema.(*object)
	if !isObject {
		return nil, true
	}
	if v, ok := o.values["example"]; ok {
		return v, true
	}
	if list, _ := o.values["examples"].([]any); len(list) > 0 {
		return list[0], true
	}
	for _, k := range []string{"const", "default"} {
		if v, ok := o.values[k]; ok && v != nil {
			return v, true
		}
	}
	if enum, _ := o.values["enum"].([]any); len(enum) > 0 {
		return enum[0], true
	}

	if all, _ := o.values["allOf"].([]any); len(all) > 0 {
		merged := newObject()
		var last any
		for _, part := range all {
			v, ok := s.value(part, depth+1)
			if !ok {
				continue
			}
			if p, isObj := v.(*object); isObj {
				for _, k := range p.keys {
					merged.set(k, p.values[k])
				}
			} else if v != nil {
				last = v
			}
		}
		s.properties(o, merged, depth)
		if len(merged.keys) == 0 && last != nil {
			return last, true
		}
		return merged, true
	}
	for _, k := range []string{"oneOf", "anyOf"} {
		options, _ := o.values[k].([]any)
		if len(options) == 0 {
			continue
		}
		for _, option := range options {
			if v, ok := s.value(option, depth+1); ok && v != nil {
				if p, isObj := v.(*object); isObj {
					merged := newObject()
					for _, k := range p.keys {
						merged.set(k, p.values[k])
					}
					s.properties(o, merged, depth)
					return merged, true
				}
				return v, true
			}
		}
		if o.values["properties"] == nil {
			return nil, true
		}
	}

	switch schemaType(o) {
	case "object":
		out := newObject()
		s.properties(o, out, depth)
		return out, true
	case "array":
		if item, ok := s.value(o.values["items"], depth+1); ok && item != nil {
			return []any{item}, true
		}
		return []any{}, true
	case "string":
		return sampleString(getString(o, "format")), true
	case "integer", "number":
		return sampleNumber(o), true
	case "boolean":
		return true, true
	}
	return nil, true
}

func (s *sampler) properties(o, into *object, depth int) {
	props := get(o, "properties")
	for _, k := range keys(props) {
		p := get(props, k)
		if hidden, _ := get(s.doc.deref(p), "writeOnly").(bool); hidden {
			continue // passwords and such never come back in a response
		}
		if v, ok := s.value(p, depth+1); ok {
			into.set(k, v)
		}
	}
}

func schemaType(o *object) string {
	switch t := o.values["type"].(type) {
	case string:
		return t
	case []any: // OpenAPI 3.1 writes nullable as ["string", "null"]
		for _, v := range t {
			if s, _ := v.(string); s != "" && s != "null" {
				return s
			}
		}
	}
	switch {
	case o.values["properties"] != nil, o.values["additionalProperties"] != nil:
		return "object"
	case o.values["items"] != nil:
		return "array"
	}
	return ""
}

func sampleString(format string) string {
	switch format {
	case "date-time":
		return "2026-01-15T09:30:00Z"
	case "date":
		return "2026-01-15"
	case "time":
		return "09:30:00Z"
	case "email":
		return "user@example.com"
	case "uuid":
		return "3fa85f64-5717-4562-b3fc-2c963f66afa6"
	case "uri", "url":
		return "https://example.com"
	case "hostname":
		return "example.com"
	case "ipv4":
		return "192.0.2.1"
	case "ipv6":
		return "2001:db8::1"
	case "byte":
		return "c3RyaW5n"
	}
	return "string"
}

func sampleNumber(o *object) json.Number {
	for _, k := range []string{"minimum", "maximum"} {
		n, ok := o.values[k].(json.Number)
		if !ok {
			continue
		}
		f, err := n.Float64()
		if err == nil && (k == "minimum" && f > 1 || k == "maximum" && f < 1) {
			return n
		}
	}
	return "1"
}
