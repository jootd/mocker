// Package socket mocks WebSockets. It stands on its own: it has its own
// tables, API and log, and the rest of Mocker only calls it from newHandler.
package socket

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jootd/mocker/mocks"
)

type Endpoint struct {
	ID        int    `db:"id" json:"id"`
	ProjectID int    `db:"project_id" json:"projectId"`
	Path      string `db:"path" json:"path"` // as for HTTP endpoints
}

// Trigger says when a rule is checked.
type Trigger string

const (
	OnRefuse  Trigger = "refuse"  // at the handshake, answers with an HTTP error
	OnConnect Trigger = "connect" // at the handshake, then sends messages
	OnMessage Trigger = "message" // for every message
)

type Format string

const (
	JSON Format = "json"
	Text Format = "text"
)

func (f Format) contentType() string {
	if f == JSON {
		return "application/json"
	}
	return "text/plain; charset=utf-8"
}

// Message is sent DelayMs after the one before it.
type Message struct {
	Body    string `json:"body"`
	DelayMs int    `json:"delayMs"`
}

// UnmarshalJSON also takes a body written as JSON instead of as a string.
func (m *Message) UnmarshalJSON(b []byte) error {
	var in struct {
		Body    json.RawMessage `json:"body"`
		DelayMs int             `json:"delayMs"`
	}
	if err := strict(b, &in); err != nil {
		return err
	}
	body, err := textOf(in.Body)
	*m = Message{body, in.DelayMs}
	return err
}

// Content is a rule without its place, as it is exported.
type Content struct {
	Name string  `db:"name" json:"name"`
	On   Trigger `db:"event" json:"on"`

	// All conditions must hold, and the message must satisfy the match mode.
	Conditions mocks.List[mocks.Condition] `db:"conditions" json:"conditions"`
	MatchMode  mocks.MatchMode             `db:"match_mode" json:"matchMode"`
	MatchBody  string                      `db:"match_body" json:"matchBody"`

	Format   Format `db:"format" json:"format"`     // of Messages and Body
	Template bool   `db:"template" json:"template"` // fill in placeholders

	Messages    mocks.List[Message] `db:"messages" json:"messages"`
	RepeatMs    int                 `db:"repeat_ms" json:"repeatMs"`   // 0 sends them once
	CloseCode   int                 `db:"close_code" json:"closeCode"` // 0 stays open
	CloseReason string              `db:"close_reason" json:"closeReason"`

	// For refusals only.
	Status int    `db:"status" json:"status"`
	Body   string `db:"body" json:"body"`
}

// Rule is one thing an endpoint does. At the handshake and for every message,
// the first rule that matches is used.
type Rule struct {
	ID         int `db:"id" json:"id"`
	EndpointID int `db:"endpoint_id" json:"-"`
	Position   int `db:"position" json:"-"`
	Content
}

func (c Content) catchAll() bool { return c.MatchMode == mocks.MatchAny && len(c.Conditions) == 0 }

// samePhase reports whether two rules compete with each other.
func (c Content) samePhase(o Content) bool { return (c.On == OnMessage) == (o.On == OnMessage) }

// blank holds the defaults for fields that are left out.
func blank() Content {
	return Content{
		On: OnMessage, MatchMode: mocks.MatchAny, Format: JSON, Template: true, Status: 401,
		Conditions: mocks.List[mocks.Condition]{}, Messages: mocks.List[Message]{},
	}
}

// echo is what a new endpoint starts with, so it answers straight away.
func echo() Content {
	c := blank()
	c.Name, c.Format, c.Messages = "Echo", Text, mocks.List[Message]{{Body: "{{body}}"}}
	return c
}

// readContent rejects misspelt fields. Ones that are left out keep their value
// in base.
func readContent(raw []byte, base Content) (Content, error) {
	var given map[string]json.RawMessage
	if err := json.Unmarshal(raw, &given); err != nil || given == nil {
		return base, errors.New("a rule must be an object")
	}
	for name, v := range given {
		switch name {
		case "body", "matchBody":
			text, err := textOf(v)
			if err != nil {
				return base, err
			}
			given[name], _ = json.Marshal(text)
		// Decoding into a list with items would mix old and new ones.
		case "conditions":
			base.Conditions = nil
		case "messages":
			base.Messages = nil
		}
	}
	merged, err := json.Marshal(given)
	if err != nil {
		return base, err
	}
	if err := strict(merged, &base); err != nil {
		return base, err
	}
	if base.Conditions == nil {
		base.Conditions = mocks.List[mocks.Condition]{}
	}
	if base.Messages == nil {
		base.Messages = mocks.List[Message]{}
	}
	return base, nil
}

// textOf returns a JSON string's text, and any other JSON value as it is written.
func textOf(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || raw[0] != '"' {
		return string(raw), nil
	}
	var s string
	err := json.Unmarshal(raw, &s)
	return s, err
}

func strict(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("not readable: %w", err)
	}
	return nil
}
