package socket

import (
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/jootd/mocker/reqlog"
)

const (
	maxConnections = 100       // kept in the log
	maxLines       = 200       // messages kept per connection
	maxTranscript  = 256 << 10 // and their size
)

// Outcomes of a handshake.
const (
	Connected     = "connected"
	Refused       = "refused" // by a rule
	OriginRefused = "origin_refused"
	TooMany       = "too_many_connections"
	BadHandshake  = "bad_handshake"
)

// Check is one rule that was tried, in order.
type Check struct {
	RuleID  int    `json:"ruleId"`
	Name    string `json:"name"`
	Matched bool   `json:"matched"`
	Reason  string `json:"reason"` // why it did not match
}

// Line is one message of a connection.
type Line struct {
	ID        int       `json:"id"` // counts up from 1 within the connection
	Time      time.Time `json:"time"`
	Incoming  bool      `json:"incoming"` // from the app
	Body      string    `json:"body"`
	Truncated bool      `json:"truncated"`
	Binary    bool      `json:"binary"`
	// The rule that answered an incoming message, or that sent an outgoing one.
	RuleID int     `json:"ruleId"`
	Rule   string  `json:"rule"`
	ByHand bool    `json:"byHand"`
	Checks []Check `json:"checks"` // only when no rule matched
}

// Connection is what the list shows.
type Connection struct {
	ID          int64      `json:"id"`
	EndpointID  int        `json:"endpointId"`
	Time        time.Time  `json:"time"`
	Path        string     `json:"path"`
	Query       string     `json:"query"`
	Status      int        `json:"status"`
	Outcome     string     `json:"outcome"`
	Open        bool       `json:"open"`
	Ended       *time.Time `json:"ended"`
	CloseCode   int        `json:"closeCode"` // 0 when the connection just broke off
	CloseReason string     `json:"closeReason"`
	ClosedBy    string     `json:"closedBy"` // "mocker", "app" or ""
	Messages    int        `json:"messages"`
	Unanswered  int        `json:"unanswered"`
}

type Detail struct {
	Connection
	Message string          `json:"message"` // why it was refused
	Headers []reqlog.Header `json:"headers"`
	Checks  []Check         `json:"checks"` // at the handshake
	Lines   []Line          `json:"lines"`  // the latest ones
	size    int
}

// connLog keeps the most recent connections in memory, like package reqlog.
type connLog struct {
	mu      sync.Mutex
	nextID  int64
	entries []*Detail // oldest first
}

func newLog() *connLog { return &connLog{nextID: time.Now().UnixMilli()} }

// start returns an entry to fill in and add. Its headers hide credentials.
func (l *connLog) start(endpointID int, r *http.Request) *Detail {
	var e reqlog.Entry
	e.SetRequest(r)
	return &Detail{
		Connection: Connection{EndpointID: endpointID, Path: e.Path, Query: e.Query},
		Headers:    e.Headers, Checks: []Check{}, Lines: []Line{},
	}
}

// add stores d, which must not be used afterwards, and returns its id.
func (l *connLog) add(d *Detail) int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	d.ID, d.Time = l.nextID, time.Now()
	l.nextID++
	if len(l.entries) >= maxConnections {
		// Open connections are the interesting ones; drop them last.
		i := max(0, slices.IndexFunc(l.entries, func(d *Detail) bool { return !d.Open }))
		l.entries = slices.Delete(l.entries, i, i+1)
	}
	l.entries = append(l.entries, d)
	return d.ID
}

// find needs the lock. It returns nil for entries that were dropped or cleared.
func (l *connLog) find(id int64) *Detail {
	for _, d := range l.entries {
		if d.ID == id {
			return d
		}
	}
	return nil
}

func (l *connLog) line(id int64, body []byte, binary bool, line Line) {
	var e reqlog.Entry
	e.SetBody(body)
	line.Body, line.Truncated, line.Binary = e.Body, e.Truncated, e.Binary || binary
	if line.Binary {
		line.Body = ""
	}
	if line.Checks == nil {
		line.Checks = []Check{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	d := l.find(id)
	if d == nil {
		return
	}
	d.Messages++
	if line.Incoming && line.RuleID == 0 {
		d.Unanswered++
	}
	line.ID, line.Time = d.Messages, time.Now()
	d.Lines = append(d.Lines, line)
	d.size += len(line.Body)
	drop := 0
	for drop < len(d.Lines)-1 && (len(d.Lines)-drop > maxLines || d.size > maxTranscript) {
		d.size -= len(d.Lines[drop].Body)
		drop++
	}
	d.Lines = slices.Delete(d.Lines, 0, drop)
}

func (l *connLog) end(id int64, code int, reason, by string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if d := l.find(id); d != nil {
		now := time.Now()
		d.Open, d.Ended, d.CloseCode, d.CloseReason, d.ClosedBy = false, &now, code, reason, by
	}
}

// list returns an endpoint's connections, newest first.
func (l *connLog) list(endpointID int) []Connection {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Connection{}
	for _, d := range slices.Backward(l.entries) {
		if d.EndpointID == endpointID {
			out = append(out, d.Connection)
		}
	}
	return out
}

func (l *connLog) get(id int64) (Detail, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	d := l.find(id)
	if d == nil {
		return Detail{}, false
	}
	out := *d
	out.Lines = slices.Clone(d.Lines)
	return out, true
}

// clear removes an endpoint's closed connections.
func (l *connLog) clear(endpointID int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = slices.DeleteFunc(l.entries, func(d *Detail) bool { return d.EndpointID == endpointID && !d.Open })
}
