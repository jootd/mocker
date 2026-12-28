// Package bundle is the file format for exporting and importing projects.
// It has no ids or timestamps, so exporting unchanged mocks gives the same file.
package bundle

import (
	"encoding/json"

	"github.com/jootd/mocker/mocks"
)

const Version = 1

type File struct {
	Mocker   int       `json:"mocker"` // format version
	Projects []Project `json:"projects"`
}

type Project struct {
	Name      string     `json:"name"`
	CORS      bool       `json:"cors"`
	Endpoints []Endpoint `json:"endpoints"`
}

type Endpoint struct {
	Method    string     `json:"method"`
	Path      string     `json:"path"`
	Responses []Response `json:"responses"`
}

type Response struct {
	Name        string            `json:"name"`
	Conditions  []mocks.Condition `json:"conditions"`
	MatchMode   mocks.MatchMode   `json:"matchMode"`
	MatchBody   string            `json:"matchBody"`
	Status      int               `json:"status"`
	ContentType string            `json:"contentType"`
	Headers     []mocks.Header    `json:"headers"`
	Body        string            `json:"body"`
	Template    bool              `json:"template"`
	DelayMs     int               `json:"delayMs"`
}

// UnmarshalJSON starts from the defaults, so hand-written files can be short.
func (r *Response) UnmarshalJSON(b []byte) error {
	type plain Response
	out := plain(FromMock(mocks.Default()))
	out.Name = ""
	if err := json.Unmarshal(b, &out); err != nil {
		return err
	}
	*r = Response(out)
	return nil
}

func FromMock(p mocks.Response) Response {
	r := Response{
		Name: p.Name, Conditions: p.Conditions, MatchMode: p.MatchMode, MatchBody: p.MatchBody,
		Status: p.Status, ContentType: p.ContentType, Headers: p.Headers, Body: p.Body,
		Template: p.Template, DelayMs: p.DelayMs,
	}
	if r.Conditions == nil {
		r.Conditions = []mocks.Condition{}
	}
	if r.Headers == nil {
		r.Headers = []mocks.Header{}
	}
	return r
}

func (r Response) Mock() mocks.Response {
	return mocks.Response{
		Name: r.Name, Conditions: r.Conditions, MatchMode: r.MatchMode, MatchBody: r.MatchBody,
		Status: r.Status, ContentType: r.ContentType, Headers: r.Headers, Body: r.Body,
		Template: r.Template, DelayMs: r.DelayMs,
	}
}

// Tree is the project as the store takes it.
func (p Project) Tree() mocks.Tree {
	t := mocks.Tree{Project: mocks.Project{Name: p.Name, CORS: p.CORS}}
	for _, e := range p.Endpoints {
		t.Endpoints = append(t.Endpoints, mocks.Branch{Endpoint: mocks.Endpoint{Method: e.Method, Path: e.Path}, Responses: e.Mocks()})
	}
	return t
}

func (e Endpoint) Mocks() []mocks.Response {
	var out []mocks.Response
	for _, r := range e.Responses {
		out = append(out, r.Mock())
	}
	return out
}
