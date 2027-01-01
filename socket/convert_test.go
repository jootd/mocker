package socket

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func converts(t *testing.T, raw string, fromApp bool) conversion {
	t.Helper()
	c, err := convert([]byte(raw), fromApp)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// has looks for texts in the JSON of v, without its line breaks.
func has(t *testing.T, v any, texts ...string) {
	t.Helper()
	raw, _ := json.Marshal(v)
	s := strings.NewReplacer(`\n`, "", `\"`, `'`, `\u003c`, "<").Replace(string(raw))
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	for _, want := range texts {
		if !strings.Contains(s, want) {
			t.Errorf("no %s in\n%s", want, s)
		}
	}
}

const v3 = `
asyncapi: 3.0.0
info: {title: Shop}
servers:
  live: {host: example.com, pathname: '/{v}/', protocol: wss, variables: {v: {default: v1}}}
channels:
  feed:
    address: orders/{order id}
    messages:
      ping: {$ref: '#/components/messages/ping'}
      pong: {$ref: '#/components/messages/pong'}
      news: {payload: {oneOf: [{$ref: '#/components/schemas/Up'}, {type: object, properties: {type: {const: down}}}]}}
operations:
  ping:
    action: receive
    channel: {$ref: '#/channels/feed'}
    messages: [{$ref: '#/channels/feed/messages/ping'}]
    reply: {messages: [{$ref: '#/channels/feed/messages/pong'}]}
  news:
    action: send
    channel: {$ref: '#/channels/feed'}
    messages: [{$ref: '#/channels/feed/messages/news'}]
components:
  messages:
    ping:
      correlationId: {location: '$message.payload#/meta/id'}
      payload:
        type: object
        required: [event]
        properties: {event: {const: ping}, v: {enum: [2]}, meta: {type: object, properties: {id: {type: integer}, kind: {const: x}}}}
    pong:
      correlationId: {location: '$message.payload#/ref'}
      payload: {type: object, properties: {event: {const: pong}, ref: {type: integer}}}
  schemas:
    Up: {type: object, properties: {type: {const: up}, self: {$ref: '#/components/schemas/Up'}}}
`

func TestConvertAsyncAPI3(t *testing.T) {
	c := converts(t, v3, false)
	if c.Title != "Shop" || len(c.Endpoints) != 1 || len(c.Endpoints[0].Rules) != 1 {
		t.Fatalf("%+v", c)
	}
	e := c.Endpoints[0]
	if e.Path != "/v1/orders/{order_id}" {
		t.Error(e.Path)
	}
	// meta is optional, so it isn't a condition.
	if got := e.Rules[0].Conditions; len(got) != 2 || got[0].Value != "ping" || got[1].Value != "2" {
		t.Errorf("%+v", got)
	}
	has(t, e.Rules[0], `{ 'event': 'pong', 'ref': {{body.meta.id}}}`, `"template":true`)
	has(t, e.Unprompted, `"name":"Up"`, `'type': 'down'`)

	// Seen from the app, it only sends the news.
	if _, err := convert([]byte(strings.Replace(v3, "action: receive", "action: send", 1)), true); err != nil {
		t.Error(err)
	}
	has(t, converts(t, v3, true), `"rules":[]`, `"name":"ping"`, "The app can send Up")
}

func TestConvertAsyncAPI2(t *testing.T) {
	c := converts(t, `{"asyncapi":"2.6.0","servers":{"ws":{"url":"wss://example.com/api","protocol":"wss"},"k":{"url":"k:9092","protocol":"kafka"}},
		"channels":{
			"/chat":{"publish":{"message":{"name":"say","payload":{"type":"string"}}},
				"subscribe":{"message":{"oneOf":[{"name":"text","contentType":"text/plain","payload":{"type":"string","example":"hi"}},{"$ref":"#/components/messages/loop"}]}}},
			"topic":{"servers":["k"],"subscribe":{"message":{"payload":{"type":"string"}}}},
			"/far":{"subscribe":{"message":{"name":"far","payload":{"$ref":"other.yaml#/x"}}}},
			"/avro":{"subscribe":{"message":{"name":"avro","schemaFormat":"application/vnd.apache.avro;version=1.9.0","payload":{"type":"record"}}}},
			"/a/b{c}":{"subscribe":{"message":{"payload":{"type":"string"}}}}},
		"components":{"messages":{"loop":{"oneOf":[{"$ref":"#/components/messages/loop"},{"name":"end","payload":{"const":1}}]}}}}`, false)
	has(t, c, `"path":"/api/chat"`, `{"name":"text","body":"hi","format":"text"}`, `"name":"end"`,
		"The app can send say", "topic: it uses kafka", "other.yaml", "avro: its format", "shares its path segment")
}

func TestConvertRefuses(t *testing.T) {
	for raw, want := range map[string]string{
		"": "can't be read", "hello": "neither", "{}": "neither", `{"openapi":"3.0.0"}`: "neither", "a: [": "can't be read",
		"asyncapi: 1.0.0":               "1.0.0 is not supported",
		"asyncapi: 3.0.0":               "no WebSocket messages",
		`{"log":{"entries":[]}}`:        "Open DevTools before",
		`{"asyncapi":"3.0.0","x":[1,2}`: "can't be read",
		`{"asyncapi":"2.0.0","channels":{"/x":{"publish":{"message":{"name":"only"}}}}}`: "names no answer",
	} {
		if _, err := convert([]byte(raw), false); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", raw, err, want)
		}
	}
}

func recording(frames string) string {
	return `{"log":{"entries":[{"request":{"url":"https://example.com/"}},{"startedDateTime":"1970-01-01T00:01:39.500Z",
		"request":{"url":"wss://example.com/ws?token=secret"},"_webSocketMessages":[` + frames + `]}]}}`
}

func TestConvertRecording(t *testing.T) {
	c := converts(t, recording(`
		{"type":"receive","time":100,"opcode":1,"data":"{\"hello\": 1}"},
		{"type":"send","time":101,"opcode":1,"data":"{\"op\":\"sub\",\"to\":\"a\",\"id\":7}"},
		{"type":"send","time":101.1,"opcode":1,"data":"{\"op\":\"sub\",\"to\":\"b\",\"id\":8}"},
		{"type":"receive","time":101.2,"opcode":1,"data":"{\"ok\":\"a\", \"id\": 7}"},
		{"type":"receive","time":101.3,"opcode":1,"data":"{\"ok\":\"b\",\"id\":8}"},
		{"type":"receive","time":191.3,"opcode":1,"data":"{\"tick\":1}"},
		{"type":"receive","time":192,"opcode":2,"data":"AAA="},
		{"type":"send","time":193,"opcode":1,"data":"PING"},
		{"type":"receive","time":193.02,"opcode":1,"data":"PONG {{x}}"},
		{"type":"send","time":194,"opcode":1,"data":"bye"}`), false)
	if c.Kind != "recording" || c.Title != "example.com" || c.Endpoints[0].Path != "/ws" {
		t.Fatalf("%+v", c)
	}
	rules := c.Endpoints[0].Rules
	var names []string
	for _, r := range rules {
		names = append(names, r.Name)
	}
	if got := strings.Join(names, "|"); got != "sub|sub|Any other sub|PING|Connected" {
		t.Fatal(got)
	}
	has(t, rules[0], `'to': 'a'`, `{'ok':'a', 'id': {{body.id}}}`, `"delayMs":200`)
	has(t, rules[1], `'to': 'b'`, `"delayMs":60000`)
	has(t, rules[3], `"matchMode":"exact"`, `"format":"text","template":false`)
	has(t, rules[4], `"on":"connect"`, `"delayMs":500`)
	has(t, c.Notes, "1 binary", "longer than a minute", "1 messages from the app")
	if raw, _ := json.Marshal(c); strings.Contains(string(raw), "secret") {
		t.Error("the query should be left out")
	}
}

func TestConvertLongRecording(t *testing.T) {
	var b strings.Builder
	for i := range 20000 {
		fmt.Fprintf(&b, `{"type":"send","time":1,"opcode":1,"data":"{\"q\":%d,\"id\":%d}"},{"type":"receive","time":1,"opcode":1,"data":"{\"id\":%d}"},`, i, i, i)
	}
	for range maxReplies + 10 {
		b.WriteString(`{"type":"receive","time":1,"opcode":1,"data":"{\"id\":0}"},`)
	}
	start := time.Now()
	c := converts(t, recording(strings.TrimSuffix(b.String(), ",")), false)
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("took %v", took)
	}
	if n := len(c.Endpoints[0].Rules); n != maxRecorded {
		t.Errorf("%d rules", n)
	}
	if n := len(c.Endpoints[0].Rules[0].Messages); n != maxReplies {
		t.Errorf("%d messages", n)
	}
	has(t, c.Notes, "different conversations", "got 1011 messages")
}

func TestConvertHugeRecording(t *testing.T) {
	big := strings.Repeat("x", maxText/3)
	frame := `{"type":"receive","time":1,"opcode":1,"data":"` + big + `"},`
	c := converts(t, recording(`{"type":"send","time":1,"opcode":1,"data":"go"},`+strings.TrimSuffix(strings.Repeat(frame, 5), ",")), false)
	if n := len(c.Endpoints[0].Rules[0].Messages); n != 3 {
		t.Errorf("%d messages", n)
	}
	has(t, c.Notes, "first 3 of 5")
}

func TestConvertFirefoxRecording(t *testing.T) {
	_, err := convert([]byte(`{"log":{"creator":{"name":"Firefox","version":"163.0"},"entries":[{"request":{"url":"wss://example.com/"}}]}}`), false)
	if err == nil || !strings.Contains(err.Error(), "Firefox leaves them out") {
		t.Error(err)
	}
}
