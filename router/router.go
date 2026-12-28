// Package router serves the mocks.
package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/reqlog"
)

const (
	maxRequestBody = 32 << 20
	errorHeader    = "X-Mocker-Error"
)

// Router answers requests with the mocks in the store.
type Router struct {
	store *mocks.Store
	log   *reqlog.Log

	reloading sync.Mutex
	live      atomic.Pointer[table]
}

// New returns a router without mocks; Reload brings them in.
func New(store *mocks.Store, requests *reqlog.Log) *Router {
	r := &Router{store: store, log: requests}
	r.live.Store(&table{})
	return r
}

// Reload rebuilds every route from storage and swaps them in at once.
func (m *Router) Reload(ctx context.Context) error {
	// One at a time, so an older read can never overwrite a newer one.
	m.reloading.Lock()
	defer m.reloading.Unlock()

	projects, err := m.store.Projects(ctx)
	if err != nil {
		return fmt.Errorf("load projects: %w", err)
	}
	endpoints, err := m.store.AllEndpoints(ctx)
	if err != nil {
		return fmt.Errorf("load endpoints: %w", err)
	}
	responses, err := m.store.AllResponses(ctx)
	if err != nil {
		return fmt.Errorf("load responses: %w", err)
	}
	t, skipped := buildTable(projects, endpoints, responses)
	for _, problem := range skipped {
		log.Print(problem)
	}
	m.live.Store(t)
	return nil
}

// decision is how a request will be answered.
type decision struct {
	entry    reqlog.Entry
	cors     bool
	response *mocks.Response // nil when Mocker answers itself
}

func (d *decision) fail(status int, outcome, message string) {
	d.entry.Status, d.entry.Outcome, d.entry.Message = status, outcome, message
}

func (m *Router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d := m.decide(w, r)
	// Logged before any delay, so slow mocks show up at once.
	m.log.Add(d.entry)

	if d.cors {
		allowOrigin(w, r)
	}
	switch {
	case d.response != nil:
		respond(w, r, *d.response)
	case d.entry.Outcome == reqlog.Preflight:
		answerPreflight(w, r)
	default:
		writeError(w, d.entry.Status, d.entry.Outcome, d.entry.Message)
	}
}

func (m *Router) decide(w http.ResponseWriter, r *http.Request) decision {
	t := m.live.Load()
	path := r.URL.Path
	d := decision{}
	d.entry.SetRequest(r)
	d.entry.Preflight = isPreflight(r)

	rt, allowed := t.find(r.Method, path)
	proj := t.findProject(path)
	if rt != nil {
		proj = rt.project
		d.entry.EndpointID = rt.id
	}
	if proj != nil {
		d.cors = proj.cors
		d.entry.ProjectID = proj.id
		d.entry.MockPath = proj.mockPath(path)
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBody))
	d.entry.SetBody(body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			d.fail(http.StatusRequestEntityTooLarge, reqlog.BodyTooLarge, "The request body is larger than 32 MB.")
		} else {
			d.fail(http.StatusBadRequest, reqlog.UnreadableBody, "The request body could not be read.")
		}
		return d
	}

	if rt == nil {
		switch {
		case proj == nil:
			d.fail(http.StatusNotFound, reqlog.ProjectNotFound, fmt.Sprintf("No project matches %s.", path))
		case proj.cors && d.entry.Preflight:
			d.entry.Status, d.entry.Outcome = http.StatusNoContent, reqlog.Preflight
		case len(allowed) > 0:
			d.fail(http.StatusNotFound, reqlog.EndpointNotFound, fmt.Sprintf("%s is mocked for %s, not %s.", path, strings.Join(allowed, ", "), r.Method))
		default:
			d.fail(http.StatusNotFound, reqlog.EndpointNotFound, fmt.Sprintf("No endpoint in this project matches %s %s.", r.Method, path))
		}
		return d
	}

	f := facts{query: r.URL.Query(), header: r.Header, host: r.Host, params: rt.params(path), method: r.Method, body: body}
	for i := range rt.rules {
		rule := &rt.rules[i]
		reason := rule.check(&f)
		check := reqlog.Check{
			ResponseID: rule.response.ID,
			Name:       rule.response.Name,
			Mode:       string(rule.response.MatchMode),
			Conditions: len(rule.response.Conditions),
			Matched:    reason == "",
			Reason:     reason,
		}
		d.entry.Checks = append(d.entry.Checks, check)
		if check.Matched {
			d.response = rule.render(&f)
			d.entry.Status, d.entry.Outcome, d.entry.Response = rule.response.Status, reqlog.Matched, rule.response.Name
			return d
		}
	}
	message := fmt.Sprintf("%s %s exists, but no response rule matches this request.", r.Method, path)
	if len(rt.rules) == 0 {
		message = fmt.Sprintf("%s %s exists, but has no responses yet.", r.Method, path)
	}
	d.fail(http.StatusNotFound, reqlog.NoResponse, message)
	return d
}

func respond(w http.ResponseWriter, r *http.Request, p mocks.Response) {
	if p.DelayMs > 0 {
		timer := time.NewTimer(time.Duration(p.DelayMs) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.Context().Done():
			return
		}
	}
	setHeaders(w, p.Headers)
	if p.ContentType != "" {
		w.Header().Set("Content-Type", p.ContentType)
	}
	if p.Body != "" {
		sandbox(w)
	}
	w.WriteHeader(p.Status)
	// Fails for statuses that carry no body, such as 204; nothing to do then.
	_, _ = io.WriteString(w, p.Body)
}

// sandbox keeps a mocked page away from the admin, which shares its origin:
// a script in an imported mock could otherwise use the login of whoever opens
// it. Scripts still run, but the page has no origin of its own.
func sandbox(w http.ResponseWriter) {
	t, _, _ := strings.Cut(strings.ToLower(w.Header().Get("Content-Type")), ";")
	t = strings.TrimSpace(t)
	switch t {
	case "text/plain", "text/css", "text/csv", "text/javascript", "application/javascript", "text/event-stream",
		"application/x-ndjson", "application/x-www-form-urlencoded", "application/octet-stream", "application/yaml":
		return
	}
	if IsJSON(t) {
		return
	}
	w.Header().Add("Content-Security-Policy", "sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads")
}

// writeError marks the answer as Mocker's own, so it isn't mistaken for a mock.
func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set(errorHeader, code)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}
