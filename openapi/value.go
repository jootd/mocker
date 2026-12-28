package openapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// object is a JSON object that remembers its key order, so generated bodies
// read like the spec they came from.
type object struct {
	keys   []string
	values map[string]any
}

func newObject() *object { return &object{values: map[string]any{}} }

func (o *object) set(k string, v any) {
	if _, ok := o.values[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.values[k] = v
}

// Lookups accept anything, so a malformed spec reads as an incomplete one.
func get(v any, path ...string) any {
	for _, k := range path {
		o, ok := v.(*object)
		if !ok {
			return nil
		}
		v = o.values[k]
	}
	return v
}

func getString(v any, path ...string) string {
	s, _ := get(v, path...).(string)
	return s
}

func keys(v any) []string {
	if o, ok := v.(*object); ok {
		return o.keys
	}
	return nil
}

// placeholder is written without quotes, for {{path.id}} as a number.
type placeholder string

// decode reads JSON or YAML into *object, []any, string, json.Number, bool or nil.
func decode(raw []byte) (any, error) {
	if json.Valid(raw) {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		return decodeJSON(dec)
	}
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("the file is empty")
		}
		return nil, err
	}
	// Aliases can expand a tiny file into gigabytes, so expansion is capped.
	budget := 5_000_000
	return fromYAML(&doc, 0, &budget)
}

func decodeJSON(dec *json.Decoder) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t {
	case json.Delim('{'):
		o := newObject()
		for dec.More() {
			k, err := dec.Token()
			if err != nil {
				return nil, err
			}
			v, err := decodeJSON(dec)
			if err != nil {
				return nil, err
			}
			o.set(k.(string), v)
		}
		_, err := dec.Token()
		return o, err
	case json.Delim('['):
		list := []any{}
		for dec.More() {
			v, err := decodeJSON(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err := dec.Token()
		return list, err
	}
	return t, nil
}

func fromYAML(n *yaml.Node, depth int, budget *int) (any, error) {
	if *budget--; *budget < 0 || depth > 500 {
		return nil, errors.New("the file is nested too deeply or expands too far")
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return fromYAML(n.Content[0], depth+1, budget)
	case yaml.AliasNode:
		return fromYAML(n.Alias, depth+1, budget)
	case yaml.SequenceNode:
		list := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := fromYAML(c, depth+1, budget)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		return list, nil
	case yaml.MappingNode:
		o := newObject()
		for i := 0; i+1 < len(n.Content); i += 2 {
			v, err := fromYAML(n.Content[i+1], depth+1, budget)
			if err != nil {
				return nil, err
			}
			if n.Content[i].ShortTag() == "!!merge" {
				for _, k := range keys(v) {
					if _, exists := o.values[k]; !exists {
						o.set(k, get(v, k))
					}
				}
				continue
			}
			o.set(n.Content[i].Value, v) // 200: and "200": are the same key
		}
		return o, nil
	}
	switch n.ShortTag() {
	case "!!null":
		return nil, nil
	case "!!bool":
		var b bool
		err := n.Decode(&b)
		return b, err
	case "!!int":
		var i int64
		if json.Valid([]byte(n.Value)) {
			return json.Number(n.Value), nil
		}
		if err := n.Decode(&i); err != nil { // 0x1F and the like
			return n.Value, nil
		}
		return json.Number(strconv.FormatInt(i, 10)), nil
	case "!!float":
		if json.Valid([]byte(n.Value)) {
			return json.Number(n.Value), nil
		}
	}
	return n.Value, nil
}

func encode(v any) string {
	var b strings.Builder
	write(&b, v, "\n")
	return b.String()
}

func write(b *strings.Builder, v any, newline string) {
	inner := newline + "  "
	switch t := v.(type) {
	case *object:
		if len(t.keys) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteByte('{')
		for i, k := range t.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(inner)
			write(b, k, inner)
			b.WriteString(": ")
			write(b, t.values[k], inner)
		}
		b.WriteString(newline + "}")
	case []any:
		if len(t) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteByte('[')
		for i, item := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(inner)
			write(b, item, inner)
		}
		b.WriteString(newline + "]")
	case placeholder:
		b.WriteString(string(t))
	default:
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(t); err != nil {
			buf.Reset()
			fmt.Fprint(&buf, "null")
		}
		b.WriteString(strings.TrimSuffix(buf.String(), "\n"))
	}
}
