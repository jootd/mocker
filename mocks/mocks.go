// Package mocks defines projects, endpoints and responses, and stores them.
package mocks

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

type Project struct {
	ID   int    `db:"id"`
	Name string `db:"name"` // first part of the URL
	// CORS lets pages on any origin call the mocks from a browser.
	CORS bool `db:"cors"`
}

type Endpoint struct {
	ID        int    `db:"id"`
	ProjectID int    `db:"project_id"`
	Method    string `db:"method"`
	Path      string `db:"path"` // starts with a slash; {id} matches any segment
}

// Response is an answer together with the rule that selects it. An endpoint
// sends the first of its responses whose rule holds.
type Response struct {
	ID         int    `db:"id"`
	EndpointID int    `db:"endpoint_id"`
	Position   int    `db:"position"`
	Name       string `db:"name"`

	// All conditions must hold, and the body must satisfy the match mode.
	Conditions List[Condition] `db:"conditions"`
	MatchMode  MatchMode       `db:"match_mode"`
	MatchBody  string          `db:"match_body"`

	Status      int          `db:"status"`
	ContentType string       `db:"content_type"`
	Headers     List[Header] `db:"headers"`
	Body        string       `db:"body"`
	// Template fills in placeholders such as {{path.id}} in the body and headers.
	Template bool `db:"template"`
	DelayMs  int  `db:"delay_ms"`
}

// CatchAll reports whether the response answers every request.
func (r Response) CatchAll() bool { return r.MatchMode == MatchAny && len(r.Conditions) == 0 }

// Default is what a new endpoint starts with, so it answers straight away.
func Default() Response {
	return Response{
		Name:        "Default",
		MatchMode:   MatchAny,
		Status:      200,
		ContentType: "application/json",
		Body:        "{}",
		Template:    true,
	}
}

type MatchMode string

const (
	MatchAny      MatchMode = "any"
	MatchExact    MatchMode = "exact"
	MatchContains MatchMode = "contains"
	MatchSchema   MatchMode = "schema"
)

func (m MatchMode) Valid() bool {
	switch m {
	case MatchAny, MatchExact, MatchContains, MatchSchema:
		return true
	}
	return false
}

// Condition tests one query parameter, header, path value or body field.
type Condition struct {
	Source Source `json:"source"`
	Name   string `json:"name"`
	Op     Op     `json:"op"`
	Value  string `json:"value"`
}

type Source string

const (
	SourceQuery  Source = "query"
	SourceHeader Source = "header"
	SourcePath   Source = "path"
	SourceBody   Source = "body" // a field, such as items.0.sku
)

type Op string

const (
	OpEquals   Op = "equals"
	OpContains Op = "contains"
	OpRegex    Op = "regex"
	OpPresent  Op = "present"
	OpAbsent   Op = "absent"
)

type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// List is a slice kept as JSON in one column. Read back, it is never nil.
type List[T any] []T

func (l List[T]) Value() (driver.Value, error) {
	if l == nil {
		return "[]", nil
	}
	b, err := json.Marshal([]T(l))
	return string(b), err
}

func (l *List[T]) Scan(v any) error {
	text, ok := v.(string)
	if !ok {
		return fmt.Errorf("read a list from %T", v)
	}
	out := []T{}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return err
	}
	*l = out
	return nil
}
