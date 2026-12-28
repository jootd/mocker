package openapi

import (
	"errors"
	"strings"
	"testing"

	"github.com/jootd/mocker/bundle"
)

const spec = `
openapi: 3.1.0
info: {title: "Pet Store & Co."}
paths:
  x-internal: {}
  /pets/{pet.id}:
    parameters: [{name: pet.id, in: path}]
    get:
      responses:
        404: {description: "Not here", content: {application/json: {schema: {$ref: "#/components/schemas/Error"}}}}
        "200":
          description: |
            One pet
            with details
          headers: {X-Rate: {schema: {type: integer, minimum: 60}}, Content-Type: {schema: {type: string}}}
          content:
            text/html: {}
            application/json: {schema: {$ref: "#/components/schemas/Pet"}}
    delete:
      responses: {"204": {description: ""}, 4XX: {}}
  /files/{name}.json:
    get: {responses: {}}
  /errors: {get: {responses: {"404": {}, "400": {}}}, put: {responses: {"410": {}}}}
  /raw:
    get: {responses: {default: {content: {application/json: {example: '{"b": 1, "a": "{{x}}"}'}}}}}
    post: {responses: {"201": {content: {application/json: {examples: {one: {$ref: "#/components/examples/One"}}}}}}}
    put: {responses: {"200": {content: {application/json: {schema: {$ref: "other.yaml#/A"}}}}}}
components:
  examples: {One: {value: [1, 2.50]}}
  schemas:
    Error: {type: object, properties: {message: {type: string}}}
    Pet:
      allOf:
        - {type: object, properties: {id: {type: integer}, name: {type: [string, "null"], examples: [Rex]}, secret: {type: string, writeOnly: true}}}
        - properties:
            parent: {$ref: "#/components/schemas/Pet"}
            friends: {type: array, items: {$ref: "#/components/schemas/Pet"}}
            born: {type: string, format: date, example: 2020-02-03}
            kind: {enum: [dog, cat]}
            owner: {oneOf: [{type: "null"}, {type: string, format: email}]}
`

func TestConvert(t *testing.T) {
	p, notes, err := Convert([]byte(spec))
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "pet-store-co" {
		t.Errorf("name %q", p.Name)
	}
	byKey := map[string]bundle.Endpoint{}
	for _, e := range p.Endpoints {
		byKey[e.Method+" "+e.Path] = e
	}
	if len(byKey) != 7 {
		t.Errorf("endpoints: %v", byKey)
	}

	get := byKey["GET /pets/{pet_id}"].Responses
	if len(get) != 2 {
		t.Fatalf("%+v", get)
	}
	if r := get[0]; r.Status != 404 || r.Name != "Not here" || len(r.Conditions) != 1 || r.Conditions[0].Value != "code=404" {
		t.Errorf("%+v", r)
	}
	r := get[1]
	want := `{
  "id": {{path.pet_id}},
  "name": "Rex",
  "friends": [],
  "born": "2020-02-03",
  "kind": "dog",
  "owner": "user@example.com"
}`
	if r.Body != want || r.Status != 200 || r.Name != "One pet" || !r.Template || len(r.Conditions) != 0 || r.ContentType != "application/json" {
		t.Errorf("%+v\n%s", r, r.Body)
	}
	if len(r.Headers) != 1 || r.Headers[0].Value != "60" {
		t.Errorf("headers %+v", r.Headers)
	}

	if r := byKey["DELETE /pets/{pet_id}"].Responses; len(r) != 2 || r[0].Status != 400 || r[1].Status != 204 || r[1].Body != "" || r[1].Name != "No Content" {
		t.Errorf("%+v", r)
	}
	if r := byKey["GET /errors"].Responses; len(r) != 3 || r[2].Status != 200 || len(r[2].Conditions) != 0 {
		t.Errorf("only errors documented: %+v", r)
	}
	if r := byKey["PUT /errors"].Responses; len(r) != 1 || r[0].Status != 410 || len(r[0].Conditions) != 0 {
		t.Errorf("gone: %+v", r)
	}
	if r := byKey["GET /raw"].Responses[0]; r.Template || r.Body != "{\n  \"b\": 1,\n  \"a\": \"{{x}}\"\n}" {
		t.Errorf("literal braces: %+v", r)
	}
	if r := byKey["POST /raw"].Responses[0]; r.Status != 201 || r.Body != "[\n  1,\n  2.50\n]" {
		t.Errorf("%+v", r)
	}
	if n := strings.Join(notes, "\n"); len(notes) != 2 || !strings.Contains(n, "/files/{name}.json") || !strings.Contains(n, "other.yaml") {
		t.Errorf("notes: %s", n)
	}
}

func TestConvertSwagger2(t *testing.T) {
	p, _, err := Convert([]byte(`{"swagger":"2.0","info":{},"produces":["application/xml","application/json"],"paths":{"/a":{"get":{"responses":{"200":{"schema":{"type":"array","items":{"$ref":"#/definitions/A"}},"headers":{"X-N":{"type":"integer"}}}}}}},"definitions":{"A":{"properties":{"n":{"type":"number","maximum":0.5}}}}}`))
	if err != nil {
		t.Fatal(err)
	}
	r := p.Endpoints[0].Responses[0]
	if p.Name != "api" || r.ContentType != "application/json" || r.Body != "[\n  {\n    \"n\": 0.5\n  }\n]" || len(r.Headers) != 1 {
		t.Errorf("%+v", p)
	}
}

func TestConvertRejects(t *testing.T) {
	for _, s := range []string{`{"a":1}`, "hello", "[]", "a: b"} {
		if _, _, err := Convert([]byte(s)); !errors.Is(err, ErrNotOpenAPI) {
			t.Errorf("%q: %v", s, err)
		}
	}
	bomb := "a: &a [x,x,x,x,x,x,x,x,x,x]\n"
	for c := 'b'; c < 'j'; c++ {
		prev := string(c - 1)
		bomb += string(c) + ": &" + string(c) + " [" + strings.TrimSuffix(strings.Repeat("*"+prev+",", 10), ",") + "]\n"
	}
	for _, s := range []string{"", "a: [", "openapi: 4.0.0", bomb} {
		if _, _, err := Convert([]byte(s)); err == nil || errors.Is(err, ErrNotOpenAPI) {
			t.Errorf("%.20q: %v", s, err)
		}
	}
}
