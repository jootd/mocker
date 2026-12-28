// Package reqlog keeps the most recent mock requests in memory.
// Nothing is written to disk: bodies may hold private data.
package reqlog

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	capacity = 300
	maxBody  = 64 << 10
)

// Outcomes. The first two are answers, the others also name Mocker's own errors.
const (
	Matched          = "matched"
	Preflight        = "cors_preflight"
	ProjectNotFound  = "project_not_found"
	EndpointNotFound = "endpoint_not_found"
	NoResponse       = "no_response_matched"
	BodyTooLarge     = "body_too_large"
	UnreadableBody   = "unreadable_body"
)

type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Check is one response rule that was tried, in order.
type Check struct {
	ResponseID int    `json:"responseId"`
	Name       string `json:"name"`
	Mode       string `json:"mode"`
	Conditions int    `json:"conditions"`
	Matched    bool   `json:"matched"`
	Reason     string `json:"reason"` // why it did not match
}

// Summary is what the list shows.
type Summary struct {
	ID         int64     `json:"id"`
	Time       time.Time `json:"time"`
	ProjectID  int       `json:"projectId"` // 0 when no project matched
	EndpointID int       `json:"endpointId"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`     // as requested
	MockPath   string    `json:"mockPath"` // without the project prefix
	Query      string    `json:"query"`
	Status     int       `json:"status"`
	Outcome    string    `json:"outcome"`
	Response   string    `json:"response"` // name of the response that answered
}

type Entry struct {
	Summary
	Message   string   `json:"message"` // the error the client got, if any
	Headers   []Header `json:"headers"`
	Body      string   `json:"body"`
	Truncated bool     `json:"truncated"`
	Binary    bool     `json:"binary"`
	Preflight bool     `json:"preflight"` // a CORS preflight, whatever the outcome
	Checks    []Check  `json:"checks"`
}

// SetRequest copies what is worth showing about r.
func (e *Entry) SetRequest(r *http.Request) {
	e.Method, e.Path, e.Query = r.Method, r.URL.Path, r.URL.RawQuery
	e.Headers = []Header{{"Host", r.Host}}
	for name, values := range r.Header {
		for _, v := range values {
			e.Headers = append(e.Headers, Header{name, mask(name, v)})
		}
	}
	slices.SortStableFunc(e.Headers, func(a, b Header) int { return strings.Compare(a.Name, b.Name) })
}

func (e *Entry) SetBody(b []byte) {
	if !utf8.Valid(b) {
		e.Binary = true
		return
	}
	if len(b) > maxBody {
		e.Truncated = true
		b = b[:maxBody]
	}
	e.Body = strings.ToValidUTF8(string(b), "") // the cut may split a character
}

// Sensitive reports whether a header's value is kept out of the log.
func Sensitive(name string) bool {
	switch http.CanonicalHeaderKey(name) {
	case "Authorization", "Proxy-Authorization", "Cookie", "X-Api-Key":
		return true
	}
	return false
}

// mask hides credentials, since everyone on the team can read the log. The scheme stays, since a wrong one is a common mistake.
func mask(name, value string) string {
	if !Sensitive(name) {
		return value
	}
	if scheme, _, ok := strings.Cut(value, " "); ok && strings.HasSuffix(name, "Authorization") {
		return scheme + " ••••••"
	}
	return "••••••"
}

type Log struct {
	mu      sync.RWMutex
	nextID  int64
	entries []Entry // oldest first
}

func New() *Log {
	// Starting from the clock keeps old links from hitting new entries after a restart.
	return &Log{nextID: time.Now().UnixMilli()}
}

func (l *Log) Add(e Entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e.ID = l.nextID
	l.nextID++
	e.Time = time.Now()
	if len(l.entries) == capacity {
		l.entries = slices.Delete(l.entries, 0, 1)
	}
	l.entries = append(l.entries, e)
}

// belongs includes calls that hit no project: a mistyped name shows up there.
func belongs(e Entry, projectID int) bool { return e.ProjectID == projectID || e.ProjectID == 0 }

// List returns a project's requests, newest first.
func (l *Log) List(projectID int) []Summary {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := []Summary{}
	for _, e := range slices.Backward(l.entries) {
		if belongs(e, projectID) {
			out = append(out, e.Summary)
		}
	}
	return out
}

func (l *Log) Get(id int64) (Entry, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, e := range l.entries {
		if e.ID == id {
			return e, true
		}
	}
	return Entry{}, false
}

// Clear removes what List shows for the project.
func (l *Log) Clear(projectID int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = slices.DeleteFunc(l.entries, func(e Entry) bool { return belongs(e, projectID) })
}
