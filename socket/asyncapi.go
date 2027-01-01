package socket

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/openapi"
)

type asyncapi struct {
	*openapi.Doc
	out     *conversion
	fromApp bool
}

// said is a message of the document.
type said struct {
	name    string
	payload any // schema
	sample  any
	text    bool   // not JSON
	id      string // dotted field from correlationId
}

// convertAsyncAPI reads AsyncAPI 2.x and 3.x. Sending and receiving are seen
// from the program that the document describes, normally the server.
func convertAsyncAPI(raw []byte, fromApp bool, out *conversion) error {
	doc, err := openapi.ReadDoc(raw)
	if err != nil {
		return err
	}
	root := doc.Root()
	version := openapi.GetString(root, "asyncapi")
	if version == "" {
		return errUnknownFile
	}
	if !strings.HasPrefix(version, "2.") && !strings.HasPrefix(version, "3.") {
		return fmt.Errorf("AsyncAPI version %s is not supported, use 2.x or 3.x", version)
	}
	out.Kind, out.Title = "asyncapi", openapi.GetString(root, "info", "title")
	a := &asyncapi{doc, out, fromApp}
	channels := openapi.Get(root, "channels")
	for _, key := range openapi.Keys(channels) {
		channel := a.Deref(openapi.Get(channels, key))
		if strings.HasPrefix(version, "2.") {
			if e := a.endpoint(key, key, channel); e != nil {
				a.operation(e, a.messages(openapi.Get(channel, "publish", "message"), key, 0), nil, false, openapi.Get(channel, "publish") != nil)
				a.operation(e, a.messages(openapi.Get(channel, "subscribe", "message"), key, 0), nil, true, openapi.Get(channel, "subscribe") != nil)
			}
			continue
		}
		e := a.endpoint(key, openapi.GetString(channel, "address"), channel)
		if e == nil {
			continue
		}
		operations := openapi.Get(root, "operations")
		for _, name := range openapi.Keys(operations) {
			op := a.Deref(openapi.Get(operations, name))
			if lastOf(openapi.GetString(op, "channel", "$ref")) != key {
				continue
			}
			var replies []said
			if reply := a.Deref(openapi.Get(op, "reply")); reply != nil {
				replies = a.listed(openapi.Get(reply, "messages"), openapi.Get(reply, "channel"))
			}
			a.operation(e, a.listed(openapi.Get(op, "messages"), channel), replies, openapi.GetString(op, "action") == "send", true)
		}
	}
	if refs := doc.External(); len(refs) > 0 {
		out.note("%d references point to other files (such as %s) and were left empty. Bundle the document into one file to include them.", len(refs), refs[0])
	}
	return nil
}

func lastOf(ref string) string {
	s := ref[strings.LastIndex(ref, "/")+1:]
	if u, err := url.PathUnescape(s); err == nil {
		s = u
	}
	return strings.NewReplacer("~1", "/", "~0", "~").Replace(s)
}

// endpoint returns where a channel is served, or nil if it isn't a WebSocket.
func (a *asyncapi) endpoint(key, address string, channel any) *converted {
	servers := []any{}
	all := openapi.Get(a.Root(), "servers")
	if own, _ := openapi.Get(channel, "servers").([]any); len(own) > 0 {
		for _, s := range own {
			if name, ok := s.(string); ok { // 2.x
				s = openapi.Get(all, name)
			}
			servers = append(servers, a.Deref(s))
		}
	} else {
		for _, name := range openapi.Keys(all) {
			servers = append(servers, a.Deref(openapi.Get(all, name)))
		}
	}
	var server any
	rank := 0 // a WebSocket server is best, but some documents say http
	var others []string
	for _, s := range servers {
		r := 0
		switch p := strings.ToLower(openapi.GetString(s, "protocol")); p {
		case "ws", "wss":
			r = 2
		case "http", "https", "":
			r = 1
		default:
			others = append(others, p)
		}
		if r > rank {
			server, rank = s, r
		}
	}
	switch {
	case rank == 0 && len(servers) > 0:
		a.out.note("Skipped %s: it uses %s, not WebSockets.", key, strings.Join(slices.Compact(slices.Sorted(slices.Values(others))), ", "))
		return nil
	case rank == 1:
		a.out.note("The document doesn't say that %s uses WebSockets. Check that it does.", key)
	}

	base := openapi.GetString(server, "pathname")
	if u := openapi.GetString(server, "url"); u != "" { // 2.x
		if _, rest, ok := strings.Cut(u, "://"); ok {
			u = rest
		}
		if i := strings.Index(u, "/"); i >= 0 {
			base = u[i:]
		}
	}
	variables := openapi.Get(server, "variables")
	for _, name := range openapi.Keys(variables) {
		if d := openapi.GetString(a.Deref(openapi.Get(variables, name)), "default"); d != "" {
			base = strings.ReplaceAll(base, "{"+name+"}", d)
		}
	}
	base = strings.Trim(base, "/")
	path := strings.TrimPrefix(address, "/")
	if base != "" {
		path = strings.TrimSuffix(base+"/"+path, "/")
	}
	converted, err := openapi.ConvertPath(path)
	if err != nil {
		a.out.note("Skipped %s: %s.", key, err)
		return nil
	}
	return a.out.endpoint(converted)
}

// listed returns the messages a 3.x list refers to, or all of the channel.
func (a *asyncapi) listed(list, channel any) []said {
	var out []said
	if refs, _ := list.([]any); len(refs) > 0 {
		for _, r := range refs {
			out = append(out, a.message(r, lastOf(openapi.GetString(r, "$ref")))...)
		}
		return out
	}
	all := openapi.Get(a.Deref(channel), "messages")
	for _, k := range openapi.Keys(all) {
		out = append(out, a.message(openapi.Get(all, k), k)...)
	}
	return out
}

// messages returns the one or more messages of a 2.x operation.
func (a *asyncapi) messages(v any, name string, depth int) []said {
	if v == nil || depth > 3 { // it may contain itself
		return nil
	}
	if ref := openapi.GetString(v, "$ref"); ref != "" {
		name = lastOf(ref)
	}
	if many, _ := openapi.Get(a.Deref(v), "oneOf").([]any); len(many) > 0 {
		var out []said
		for i, m := range many {
			out = append(out, a.messages(m, fmt.Sprintf("%s %d", name, i+1), depth+1)...)
		}
		return out
	}
	return a.message(v, name)
}

func (a *asyncapi) message(v any, name string) []said {
	m := a.Deref(v)
	if !openapi.IsObject(m) {
		return nil
	}
	if n := openapi.GetString(m, "name"); n != "" {
		name = n
	}
	get := func(field string) any { // traits fill in what the message leaves out
		if v := openapi.Get(m, field); v != nil {
			return v
		}
		traits, _ := openapi.Get(m, "traits").([]any)
		for _, t := range traits {
			if v := openapi.Get(a.Deref(t), field); v != nil {
				return v
			}
		}
		return nil
	}

	payload := a.Deref(get("payload"))
	language, _ := get("schemaFormat").(string)
	if f := openapi.GetString(payload, "schemaFormat"); f != "" {
		language, payload = f, a.Deref(openapi.Get(payload, "schema"))
	}
	kind, _ := get("contentType").(string)
	if kind == "" {
		kind = openapi.GetString(a.Root(), "defaultContentType")
	}
	s := said{name: name, text: strings.HasPrefix(kind, "text/")}
	location := openapi.GetString(a.Deref(get("correlationId")), "location")
	if field, ok := strings.CutPrefix(location, "$message.payload#/"); ok {
		s.id = strings.ReplaceAll(field, "/", ".")
	}

	examples, _ := get("examples").([]any)
	examples = slices.DeleteFunc(slices.Clone(examples), func(e any) bool { return openapi.Get(a.Deref(e), "payload") == nil })
	readable := language == "" || strings.Contains(language, "asyncapi") || strings.Contains(language, "json") || strings.Contains(language, "openapi")
	if !readable {
		if len(examples) == 0 {
			a.out.note("Skipped the message %s: its format is %s, which Mocker can't read.", name, language)
			return nil
		}
		payload = nil
	}
	if len(examples) > 0 {
		s.payload, s.sample = payload, openapi.Get(a.Deref(examples[0]), "payload")
		if len(examples) > 1 {
			a.out.note("%s has %d examples. The first is used.", name, len(examples))
		}
		return []said{s}
	}
	for _, k := range []string{"oneOf", "anyOf"} {
		options, _ := openapi.Get(payload, k).([]any)
		if len(options) < 2 {
			continue
		}
		var out []said
		for i, o := range options {
			each := s
			each.name = lastOf(openapi.GetString(o, "$ref"))
			if each.name == "" {
				each.name = fmt.Sprintf("%s %d", name, i+1)
			}
			each.payload, each.sample = a.Deref(o), a.Sample(o)
			out = append(out, each)
		}
		return out
	}
	s.payload, s.sample = payload, a.Sample(payload)
	return []said{s}
}

func (s said) body() string {
	if text, ok := s.sample.(string); ok && s.text {
		return text
	}
	return openapi.Encode(s.sample)
}

// operation adds what the server does to e. sends is as the document says.
func (a *asyncapi) operation(e *converted, messages, replies []said, sends, exists bool) {
	if !exists {
		return
	}
	if sends != a.fromApp {
		for _, m := range messages {
			format := JSON
			if !json.Valid([]byte(m.body())) {
				format = Text
			}
			u := unprompted{shorten(m.name, 60), m.body(), format}
			if !slices.Contains(e.Unprompted, u) {
				e.Unprompted = append(e.Unprompted, u)
			}
		}
		return
	}
	for _, m := range messages {
		if len(replies) == 0 {
			a.out.note("The app can send %s, but the document names no answer to it. Add a rule if it needs one.", m.name)
			continue
		}
		rule := blank()
		rule.Name = m.name
		rule.Conditions = a.recognise(m)
		if len(rule.Conditions) == 0 {
			a.out.note("Nothing tells %s apart from other messages, so its rule matches any message.", m.name)
		}
		if slices.ContainsFunc(e.Rules, func(r Content) bool { return sameConditions(r, rule) }) {
			a.out.note("%s looks the same as another message, so only the first got a rule.", m.name)
			continue
		}
		braces := slices.ContainsFunc(replies, func(r said) bool { return strings.Contains(r.body(), "{{") })
		filled := false
		for _, r := range replies {
			body := r.body()
			if from, to := ids(m, r); from != "" && !braces {
				if v, ok := openapi.WithPlaceholder(r.sample, strings.Split(to, "."), "{{body."+from+"}}"); ok {
					body, filled = openapi.Encode(v), true
				}
			}
			rule.Messages = append(rule.Messages, Message{Body: body})
		}
		if len(rule.Messages) > maxMessages {
			rule.Messages = rule.Messages[:maxMessages]
			a.out.note("%s has more than %d answers. The rest were left out.", m.name, maxMessages)
		}
		e.Rules = append(e.Rules, finish(rule, filled))
	}
}

// ids returns the field of the question whose value goes into which field of
// the answer, or "".
func ids(question, answer said) (from, to string) {
	if question.id != "" {
		if answer.id != "" {
			return question.id, answer.id
		}
		return question.id, question.id
	}
	for _, f := range idFields {
		if openapi.Get(question.sample, f) != nil && openapi.Get(answer.sample, f) != nil {
			return f, f
		}
	}
	return "", ""
}

// recognise returns conditions on the fields that always have the same value.
func (a *asyncapi) recognise(m said) mocks.List[mocks.Condition] {
	out := mocks.List[mocks.Condition]{}
	a.fixed(m.payload, "", 0, func(field, value string) {
		if !slices.ContainsFunc(out, func(c mocks.Condition) bool { return c.Name == field }) {
			out = append(out, equals(field, value))
		}
	})
	if len(out) == 0 {
		for _, f := range kindFields {
			if v, ok := openapi.Get(m.sample, f).(string); ok && v != "" && v != "string" { // the made-up text
				out = append(out, equals(f, v))
			}
		}
	}
	return out
}

func (a *asyncapi) fixed(schema any, at string, depth int, found func(field, value string)) {
	schema = a.Deref(schema)
	if depth > 6 {
		return
	}
	parts, _ := openapi.Get(schema, "allOf").([]any)
	for _, p := range parts {
		a.fixed(p, at, depth+1, found)
	}
	required, _ := openapi.Get(schema, "required").([]any)
	props := openapi.Get(schema, "properties")
	for _, k := range openapi.Keys(props) {
		p := a.Deref(openapi.Get(props, k))
		value := openapi.Get(p, "const")
		if list, _ := openapi.Get(p, "enum").([]any); value == nil && len(list) == 1 {
			value = list[0]
		}
		switch v := value.(type) {
		case string:
			found(at+k, v)
		case json.Number, bool:
			found(at+k, fmt.Sprint(v))
		case nil:
			// An optional part may be missing, and the rule would not match.
			if slices.Contains(required, any(k)) && !strings.Contains(k, ".") {
				a.fixed(p, at+k+".", depth+1, found)
			}
		}
	}
}
