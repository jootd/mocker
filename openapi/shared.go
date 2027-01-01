package openapi

// This file lets package socket read AsyncAPI documents with the tools for
// OpenAPI ones. Nothing else depends on it.

import (
	"maps"
	"slices"
	"strings"
)

// Doc is a parsed JSON or YAML document. Its values are only meant for the
// functions below.
type Doc struct{ d *document }

func ReadDoc(raw []byte) (*Doc, error) {
	root, err := decode(raw)
	return &Doc{&document{root: root, external: map[string]bool{}}}, err
}

func (d *Doc) Root() any { return d.d.root }

// Deref follows a local $ref.
func (d *Doc) Deref(v any) any { return d.d.deref(v) }

// Sample makes up a value for a JSON Schema.
func (d *Doc) Sample(schema any) any { return d.d.sample(schema) }

// External lists the refs to other files that were met and could not be followed.
func (d *Doc) External() []string { return slices.Sorted(maps.Keys(d.d.external)) }

func Get(v any, path ...string) any          { return get(v, path...) }
func GetString(v any, path ...string) string { return getString(v, path...) }
func Keys(v any) []string                    { return keys(v) }

// Encode writes a value as indented JSON.
func Encode(v any) string { return encode(v) }

// IsObject reports whether v is a JSON object.
func IsObject(v any) bool { _, ok := v.(*object); return ok }

// WithPlaceholder returns a copy of v with text, such as {{body.id}}, in place
// of the field at path. It reports false when there is no such field.
func WithPlaceholder(v any, path []string, text string) (any, bool) {
	o, ok := v.(*object)
	if !ok || len(path) == 0 {
		return v, false
	}
	old, ok := o.values[path[0]]
	if !ok {
		return v, false
	}
	var changed any = placeholder(text)
	if len(path) > 1 {
		if changed, ok = WithPlaceholder(old, path[1:], text); !ok {
			return v, false
		}
	}
	out := newObject()
	for _, k := range o.keys {
		out.set(k, o.values[k])
	}
	out.set(path[0], changed)
	return out, true
}

// ConvertPath renames parameters that Mocker can't express.
func ConvertPath(path string) (string, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	out, _, err := convertPath(path)
	return out, err
}
