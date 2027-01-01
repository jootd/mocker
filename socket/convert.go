package socket

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/web/api"
)

const (
	maxNotes     = 40
	maxConverted = 200 // endpoints
	// Of recorded text. Importing it must stay below maxBody, with every quote escaped.
	maxText = 6 << 20
)

var errUnknownFile = errors.New("unknown file")

// conversion is what another kind of file becomes. Nothing is stored: the
// person picks what to keep, and that is imported as a Mocker file.
type conversion struct {
	Kind      string      `json:"kind"` // "asyncapi" or "recording"
	Title     string      `json:"title"`
	Endpoints []converted `json:"endpoints"`
	Notes     []string    `json:"notes"` // what to check or could not be carried over

	text int // bytes of recorded messages so far
}

type converted struct {
	Path  string    `json:"path"`
	Rules []Content `json:"rules"`
	// Messages the server sends by itself, where the file doesn't say when.
	Unprompted []unprompted `json:"unprompted"`
}

type unprompted struct {
	Name   string `json:"name"`
	Body   string `json:"body"`
	Format Format `json:"format"`
}

func (c *conversion) note(format string, args ...any) {
	n := fmt.Sprintf(format, args...)
	if !slices.Contains(c.Notes, n) {
		c.Notes = append(c.Notes, n)
	}
}

// endpoint returns the endpoint for a path, adding it if needed. nil means
// that Mocker can't have it.
func (c *conversion) endpoint(path string) *converted {
	path = api.NormalizePath(path)
	for i := range c.Endpoints {
		if api.SamePath(c.Endpoints[i].Path, path) {
			return &c.Endpoints[i]
		}
	}
	if problem := api.CheckPath(path); problem != "" {
		c.note("Skipped %s: %s", path, problem)
		return nil
	}
	if len(c.Endpoints) == maxConverted {
		c.note("Only the first %d endpoints are shown.", maxConverted)
		return nil
	}
	c.Endpoints = append(c.Endpoints, converted{Path: path, Rules: []Content{}, Unprompted: []unprompted{}})
	return &c.Endpoints[len(c.Endpoints)-1]
}

// convert reads an AsyncAPI document or a browser recording. fromApp says that
// an AsyncAPI document describes the app and not the server.
func convert(raw []byte, fromApp bool) (conversion, error) {
	out := conversion{Endpoints: []converted{}, Notes: []string{}}
	err := convertRecording(raw, &out)
	if errors.Is(err, errUnknownFile) {
		err = convertAsyncAPI(raw, fromApp, &out)
	}
	if errors.Is(err, errUnknownFile) {
		return out, bad("This is neither an AsyncAPI document, nor a HAR recording, nor an export of WebSocket mocks.")
	}
	if err != nil {
		return out, bad("This file can't be read: " + err.Error() + ".")
	}

	// One odd rule shouldn't cost the rest of the file.
	total := 0
	for i := range out.Endpoints {
		e := &out.Endpoints[i]
		e.Rules = slices.DeleteFunc(e.Rules, func(r Content) bool {
			f := checkRule(r, e.Path)
			if len(f) > 0 {
				out.note("Skipped the rule “%s”: %s", r.Name, f.first())
			}
			return len(f) > 0
		})
		// Rules that always match must not hide the others.
		slices.SortStableFunc(e.Rules, func(a, b Content) int {
			if a.catchAll() == b.catchAll() {
				return 0
			} else if b.catchAll() {
				return -1
			}
			return 1
		})
		total += len(e.Rules) + len(e.Unprompted)
	}
	if total == 0 {
		return out, bad(strings.TrimSpace("This file has no WebSocket messages to import. " + strings.Join(out.Notes, " ")))
	}
	if n := len(out.Notes) - maxNotes; n > 0 {
		out.Notes = append(out.Notes[:maxNotes], fmt.Sprintf("And %d more.", n))
	}
	return out, nil
}

// kindFields are the ones APIs use to tell their messages apart, and idFields
// the ones that tie an answer to its question.
var (
	kindFields = []string{"type", "event", "op", "method", "action", "cmd", "command", "channel"}
	idFields   = []string{"id", "reqid", "req_id", "requestId", "request_id"}
)

func equals(field, value string) mocks.Condition {
	return mocks.Condition{Source: mocks.SourceBody, Name: field, Op: mocks.OpEquals, Value: value}
}

func sameConditions(a, b Content) bool {
	return a.On == b.On && slices.Equal(a.Conditions, b.Conditions) && a.MatchMode == b.MatchMode && a.MatchBody == b.MatchBody
}

// finish sets what follows from a rule's messages.
func finish(c Content, filled bool) Content {
	c.Name = shorten(c.Name, 60)
	c.Template = filled // text from elsewhere may contain double braces
	c.Format = JSON
	for _, m := range c.Messages {
		if !filled && !json.Valid([]byte(m.Body)) {
			c.Format = Text
		}
	}
	return c
}

func shorten(s string, most int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= most {
		return s
	}
	return strings.ToValidUTF8(s[:most], "") + "…"
}
