package socket

import (
	"encoding/json"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jootd/mocker/mocks"
)

// From a recording.
const (
	maxReplies  = 1000 // per rule, which leaves room to add some by hand
	maxRecorded = 100  // rules per endpoint
)

// har is the part of a HAR file that Chrome adds for WebSockets.
type har struct {
	Log *struct {
		Creator struct{ Name string }
		Entries []struct {
			Started string `json:"startedDateTime"`
			Request struct{ URL string }
			Frames  []frame `json:"_webSocketMessages"`
		}
	}
}

type frame struct {
	Type   string  // send or receive, as seen from the app
	Time   float64 // in seconds
	Opcode int     // 1 is text, 2 is binary
	Data   string
}

// question is something the app said, with the answers it got.
type question struct {
	text    string
	fields  map[string]json.RawMessage // nil when not an object
	at      float64
	answers []frame
}

func convertRecording(raw []byte, out *conversion) error {
	var file har
	if err := json.Unmarshal(raw, &file); err != nil || file.Log == nil {
		return errUnknownFile
	}
	out.Kind = "recording"
	connections := map[string]int{}
	for _, entry := range file.Log.Entries {
		if len(entry.Frames) == 0 {
			continue
		}
		u, err := url.Parse(entry.Request.URL)
		if err != nil {
			continue
		}
		if out.Title == "" {
			out.Title = u.Host
		}
		if strings.ContainsAny(u.Path, "{} ") {
			out.note("Skipped %s: Mocker can't have this path.", u.Path)
			continue
		}
		e := out.endpoint(u.Path)
		if e == nil {
			continue
		}
		connections[e.Path]++
		if u.Query().Has("EIO") {
			out.note("%s is Socket.IO. Its messages are replayed as recorded, but Mocker doesn't understand that protocol.", e.Path)
		}
		start := 0.0
		if t, err := time.Parse(time.RFC3339, entry.Started); err == nil {
			start = float64(t.UnixMilli()) / 1000
		}
		replay(entry.Frames, start, e, out)
	}
	if len(connections) == 0 {
		if strings.Contains(strings.ToLower(file.Log.Creator.Name), "firefox") {
			out.note("Firefox leaves them out when it saves a HAR file. Record the page in Chrome or Edge instead; the mock then works for every browser.")
		} else {
			out.note("Open DevTools before the page connects, and export after some messages came in.")
		}
	}
	for path, n := range connections {
		if n > 1 {
			out.note("%s was connected to %d times. The recordings were combined.", path, n)
		}
	}
	return nil
}

func replay(frames []frame, start float64, e *converted, out *conversion) {
	var before []frame
	var asked []*question
	byID := map[string]*question{} // the latest with each id
	binary := 0
	for _, f := range frames {
		switch {
		case f.Opcode == 2:
			binary++
		case f.Opcode > 2: // pings and such
		case f.Type == "send":
			q := &question{text: f.Data, at: f.Time}
			_ = json.Unmarshal([]byte(f.Data), &q.fields)
			asked = append(asked, q)
			for _, id := range idsOf(q.fields) {
				byID[id] = q
			}
		case f.Type != "receive":
		case len(asked) == 0:
			before = append(before, f)
		default:
			q := asked[len(asked)-1]
			var fields map[string]json.RawMessage
			if json.Unmarshal([]byte(f.Data), &fields) == nil {
				for _, id := range idsOf(fields) {
					if same := byID[id]; same != nil {
						q = same
						break
					}
				}
			}
			q.answers = append(q.answers, f)
		}
	}
	if binary > 0 {
		out.note("%d binary messages on %s were left out.", binary, e.Path)
	}

	hasConnect := slices.ContainsFunc(e.Rules, func(r Content) bool { return r.On == OnConnect })
	if len(before) > 0 && !hasConnect {
		if start == 0 || start > before[0].Time {
			start = before[0].Time
		}
		rule := blank()
		rule.Name, rule.On = "Connected", OnConnect
		if rule.Messages = spaced(before, start, rule.Name, out); len(rule.Messages) > 0 {
			e.Rules = append(e.Rules, finish(rule, false))
		}
	}

	silent := 0
	var rules []Content
	general := map[string]int{} // how many different questions look alike
	seen := map[string]bool{}
	for _, q := range asked {
		if len(q.answers) == 0 {
			silent++
			continue
		}
		if stable := q.stable(); !seen[stable] {
			seen[stable] = true
			general[q.kind()]++
		}
	}
	add := func(r Content, q *question) {
		same := func(o Content) bool { return sameConditions(o, r) }
		if slices.ContainsFunc(rules, same) || slices.ContainsFunc(e.Rules, same) {
			return // the first one counts
		}
		if len(rules)+len(e.Rules) >= maxRecorded {
			out.note("%s has more than %d different conversations. The rest were left out.", e.Path, maxRecorded)
			return
		}
		var filled bool
		r.Messages = spaced(q.answers, q.at, q.label(), out)
		if len(r.Messages) == 0 {
			return
		}
		r.Messages, filled = q.fillIDs(r.Messages)
		rules = append(rules, finish(r, filled))
	}
	// Exact questions first, then one rule per kind for anything similar.
	for _, q := range asked {
		if len(q.answers) > 0 && q.fields != nil && general[q.kind()] > 1 {
			r := blank()
			r.Name, r.MatchMode, r.MatchBody = q.label(), mocks.MatchContains, q.stable()
			add(r, q)
		}
	}
	for _, q := range asked {
		if len(q.answers) == 0 {
			continue
		}
		r := blank()
		r.Name = q.label()
		if general[q.kind()] > 1 {
			r.Name = "Any other " + q.label()
		}
		if r.Conditions = q.conditions(); len(r.Conditions) == 0 {
			r.Name = q.label()
			r.MatchMode, r.MatchBody = mocks.MatchExact, q.text
			if q.fields != nil {
				r.MatchMode, r.MatchBody = mocks.MatchContains, q.stable()
			}
		}
		add(r, q)
	}
	e.Rules = append(e.Rules, rules...)
	if silent > 0 {
		out.note("%d messages from the app on %s got no answer of their own in the recording, so they have no rule.", silent, e.Path)
	}
}

// idsOf returns the ids in a message, each with the name of its field.
func idsOf(fields map[string]json.RawMessage) []string {
	var out []string
	for _, name := range idFields {
		if id := string(fields[name]); id != "" && id != "null" {
			out = append(out, name+"="+id)
		}
	}
	return out
}

// spaced turns frames into messages with the delays they had.
func spaced(frames []frame, from float64, name string, out *conversion) mocks.List[Message] {
	if len(frames) > maxReplies {
		out.note("“%s” got %d messages. The first %d are kept, then it goes quiet.", shorten(name, 60), len(frames), maxReplies)
		frames = frames[:maxReplies]
	}
	list := mocks.List[Message]{}
	for i, f := range frames {
		if out.text += len(f.Data); out.text > maxText {
			out.text -= len(f.Data)
			out.note("The recording is very large. Only the first %d of %d messages of “%s” are kept.", i, len(frames), shorten(name, 60))
			break
		}
		ms := int(math.Round((f.Time - from) * 1000))
		if ms > maxDelayMs {
			out.note("A pause in “%s” was longer than a minute and was shortened.", shorten(name, 60))
		}
		list = append(list, Message{Body: f.Data, DelayMs: min(max(ms, 0), maxDelayMs)})
		from = f.Time
	}
	return list
}

func (q *question) conditions() mocks.List[mocks.Condition] {
	out := mocks.List[mocks.Condition]{}
	for _, name := range kindFields {
		var s string
		if json.Unmarshal(q.fields[name], &s) == nil && s != "" {
			out = append(out, equals(name, s))
		}
	}
	return out
}

func (q *question) kind() string {
	var b strings.Builder
	for _, c := range q.conditions() {
		b.WriteString(c.Name + "=" + c.Value + "\n")
	}
	if b.Len() == 0 {
		return q.stable()
	}
	return b.String()
}

func (q *question) label() string {
	var values []string
	for _, c := range q.conditions() {
		values = append(values, c.Value)
	}
	if len(values) == 0 {
		return shorten(q.text, 40)
	}
	return strings.Join(values, " ")
}

// stable is the question without what changes each time it is asked.
func (q *question) stable() string {
	if q.fields == nil {
		return q.text
	}
	kept := map[string]json.RawMessage{}
	for k, v := range q.fields {
		switch strings.ToLower(k) {
		case "nonce", "ts", "time", "timestamp", "signature", "token":
			continue
		}
		if !slices.Contains(idFields, k) {
			kept[k] = v
		}
	}
	raw, _ := json.MarshalIndent(kept, "", "  ")
	return string(raw)
}

// fillIDs makes answers repeat the id they are asked with. Everything else
// stays as it was recorded.
func (q *question) fillIDs(list mocks.List[Message]) (mocks.List[Message], bool) {
	for _, m := range list {
		if strings.Contains(m.Body, "{{") || !json.Valid([]byte(m.Body)) {
			return list, false
		}
	}
	filled := false
	for i, m := range list {
		var fields map[string]json.RawMessage
		if json.Unmarshal([]byte(m.Body), &fields) != nil {
			continue
		}
		for _, name := range idFields {
			id := string(fields[name])
			if id == "" || id == "null" || id != string(q.fields[name]) {
				continue
			}
			field := regexp.MustCompile(`("` + name + `"\s*:\s*)` + regexp.QuoteMeta(id))
			// Only when it is clear which one is meant.
			if at := field.FindAllStringSubmatchIndex(m.Body, 2); len(at) == 1 {
				list[i].Body = m.Body[:at[0][3]] + "{{body." + name + "}}" + m.Body[at[0][1]:]
				filled = true
			}
		}
	}
	return list, filled
}
