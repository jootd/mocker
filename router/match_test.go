package router

import (
	"testing"

	"github.com/jootd/mocker/mocks"
)

func TestMatchers(t *testing.T) {
	const schema = `{"type":"object","required":["age"],"properties":{"age":{"type":"integer","minimum":18}}}`
	tests := []struct {
		name  string
		mode  mocks.MatchMode
		saved string
		body  string
		want  bool
	}{
		{"any matches empty", mocks.MatchAny, "", "", true},
		{"any matches text", mocks.MatchAny, "", "hello", true},
		{"exact ignores key order and spacing", mocks.MatchExact, `{"a":1,"b":[1,2]}`, `{ "b":[1,2], "a":1 }`, true},
		{"exact rejects other value", mocks.MatchExact, `{"sku":"a"}`, `{"sku":"b"}`, false},
		{"exact rejects extra field", mocks.MatchExact, `{"a":1}`, `{"a":1,"b":2}`, false},
		{"exact keeps array order", mocks.MatchExact, `[1,2]`, `[2,1]`, false},
		{"exact treats 1 and 1.0 alike", mocks.MatchExact, `{"a":1}`, `{"a":1.0}`, true},
		{"exact tells big integers apart", mocks.MatchExact, `9007199254740993`, `9007199254740992`, false},
		{"exact null is not missing", mocks.MatchExact, `{"a":null}`, `{}`, false},
		{"exact text", mocks.MatchExact, "a\r\nb", "a\nb", true},
		{"exact text differs", mocks.MatchExact, "hello", "Hello", false},
		{"exact rejects empty body", mocks.MatchExact, `{}`, "", false},
		{"contains nested", mocks.MatchContains, `{"user":{"role":"admin"}}`, `{"id":1,"user":{"role":"admin","name":"x"}}`, true},
		{"contains missing nested", mocks.MatchContains, `{"user":{"role":"admin"}}`, `{"user":{"name":"x"}}`, false},
		{"contains array element anywhere", mocks.MatchContains, `{"items":[{"sku":"b"}]}`, `{"items":[{"sku":"a"},{"sku":"b","n":1}]}`, true},
		{"contains array element absent", mocks.MatchContains, `{"items":["c"]}`, `{"items":["a","b"]}`, false},
		{"contains rejects non-JSON", mocks.MatchContains, `{}`, `nope`, false},
		{"schema valid", mocks.MatchSchema, schema, `{"age":20}`, true},
		{"schema violated", mocks.MatchSchema, schema, `{"age":3}`, false},
		{"schema missing field", mocks.MatchSchema, schema, `{}`, false},
		{"schema rejects trailing junk", mocks.MatchSchema, schema, `{"age":20} x`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := newMatcher(tt.mode, tt.saved)
			if err != nil {
				t.Fatal(err)
			}
			if got := m([]byte(tt.body)); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCompileSchemaRejectsExternalRefs(t *testing.T) {
	for _, s := range []string{
		`{"$ref":"http://example.com/s.json"}`,
		`{"properties":{"a":{"$ref":"file:///etc/passwd"}}}`,
	} {
		if _, err := CompileSchema(s); err == nil {
			t.Errorf("%s: expected an error", s)
		}
	}
	if _, err := CompileSchema(`{"definitions":{"n":{"type":"number"}},"properties":{"a":{"$ref":"#/definitions/n"}}}`); err != nil {
		t.Errorf("local ref: %v", err)
	}
}
