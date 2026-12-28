package api

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/reqlog"
)

func (a *API) listLog(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, a.log.List(id), nil
}

func (a *API) clearLog(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	a.log.Clear(id)
	return http.StatusNoContent, nil, nil
}

type logEntryJSON struct {
	reqlog.Entry
	// Whether the request has something a new response could match on.
	Matchable bool `json:"matchable"`
}

func (a *API) logEntry(r *http.Request) (reqlog.Entry, error) {
	id, err := pathID(r)
	if err != nil {
		return reqlog.Entry{}, err
	}
	e, ok := a.log.Get(int64(id))
	if !ok {
		return e, sql.ErrNoRows
	}
	return e, nil
}

func (a *API) getLogEntry(r *http.Request) (int, any, error) {
	e, err := a.logEntry(r)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, logEntryJSON{e, matchable(e)}, nil
}

// bodyUsable is false for bodies that could never match again: cut off,
// binary, or multipart, where every request picks a new boundary.
func bodyUsable(e reqlog.Entry) bool {
	if e.Truncated || e.Binary || strings.TrimSpace(e.Body) == "" {
		return false
	}
	for _, h := range e.Headers {
		if h.Name == "Content-Type" && strings.HasPrefix(strings.ToLower(h.Value), "multipart/") {
			return false
		}
	}
	return true
}

func matchable(e reqlog.Entry) bool { return e.Query != "" || bodyUsable(e) }

// responseFor matches this request's query and body. Headers are left out:
// most of them vary per client, and credentials are masked in the log.
func responseFor(e reqlog.Entry) mocks.Response {
	p := mocks.Default()
	p.Name = "From request log"
	query, _ := url.ParseQuery(e.Query) // what does parse is still useful
	for _, name := range slices.Sorted(maps.Keys(query)) {
		for _, v := range query[name] {
			p.Conditions = append(p.Conditions, mocks.Condition{Source: mocks.SourceQuery, Name: name, Op: mocks.OpEquals, Value: v})
		}
	}
	if !bodyUsable(e) {
		return p
	}
	p.MatchMode, p.MatchBody = mocks.MatchExact, e.Body
	var pretty bytes.Buffer
	if json.Indent(&pretty, []byte(e.Body), "", "  ") == nil {
		p.MatchBody = pretty.String()
	}
	return p
}

// mockFromLog turns a logged request into a mock: a new response when its
// endpoint exists, otherwise a new endpoint that also answers any other body.
func (a *API) mockFromLog(r *http.Request) (int, any, error) {
	ctx := r.Context()
	entry, err := a.logEntry(r)
	if err != nil {
		return 0, nil, err
	}
	// Path may generalise the logged one, such as /users/{id} for /users/42.
	var in struct {
		Path string `json:"path"`
	}
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	if entry.ProjectID == 0 {
		return 0, nil, badRequest{"This request didn't reach a project."}
	}
	if _, err := a.store.Project(ctx, entry.ProjectID); err != nil {
		return 0, nil, err
	}

	type created struct {
		EndpointID int `json:"endpointId"`
		ResponseID int `json:"responseId"`
	}

	if entry.EndpointID != 0 {
		_, err := a.store.Endpoint(ctx, entry.EndpointID)
		if err == nil {
			if !matchable(entry) {
				return 0, nil, badRequest{"This request has no query or body to match on."}
			}
			p := responseFor(entry)
			p.EndpointID = entry.EndpointID
			id, err := a.store.AddResponse(ctx, p)
			return http.StatusCreated, created{entry.EndpointID, id}, err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, nil, err
		}
	}

	if in.Path == "" {
		in.Path = entry.MockPath
	}
	e, err := a.checkEndpoint(ctx, mocks.Endpoint{ProjectID: entry.ProjectID, Method: entry.Method, Path: in.Path})
	if err != nil {
		return 0, nil, err
	}
	responses := []mocks.Response{mocks.Default()}
	if matchable(entry) {
		responses = append(responses, responseFor(entry))
	}
	endpointID, responseID, err := a.store.AddEndpoint(ctx, e, responses...)
	return http.StatusCreated, created{endpointID, responseID}, err
}
