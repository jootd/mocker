package socket

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/coder/websocket"
	"github.com/jmoiron/sqlx"
	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/router"
)

const maxOpen = 1000

// Server answers WebSockets with the mocks in the database.
type Server struct {
	ctx      context.Context // ends all connections
	store    store
	projects *mocks.Store
	log      *connLog

	reloading sync.Mutex
	live      atomic.Pointer[[]*liveEndpoint] // never changed once stored

	mu   sync.Mutex
	open map[int64]*conn // by log id
	busy int             // open ones and those still shaking hands
}

type liveEndpoint struct {
	Endpoint
	project mocks.Project
	path    router.SocketPath
	rules   []*liveRule
}

type liveRule struct {
	Rule
	match    *router.MessageRule
	messages []*router.Template // nil when sent as written
	body     *router.Template
}

// New creates the tables if needed and puts the mocks live. Connections close
// when ctx ends, because http.Server.Shutdown leaves them alone.
func New(ctx context.Context, db *sqlx.DB) (*Server, error) {
	if _, err := db.ExecContext(ctx, tables); err != nil {
		return nil, fmt.Errorf("create the WebSocket tables: %w", err)
	}
	s := &Server{ctx: ctx, store: store{db}, projects: mocks.NewStore(db), log: newLog(), open: map[int64]*conn{}}
	return s, s.reload(ctx)
}

// After extends the reload of the HTTP mocks, since changes to projects
// matter here too.
func (s *Server) After(reload func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := reload(ctx); err != nil {
			return err
		}
		return s.reload(ctx)
	}
}

func (s *Server) reload(ctx context.Context) error {
	s.reloading.Lock()
	defer s.reloading.Unlock()

	projects, err := s.projects.Projects(ctx)
	if err != nil {
		return err
	}
	endpoints, err := s.store.allEndpoints(ctx)
	if err != nil {
		return err
	}
	rules, err := s.store.allRules(ctx)
	if err != nil {
		return err
	}
	byID := map[int]mocks.Project{}
	for _, p := range projects {
		byID[p.ID] = p
	}
	compiled := map[int][]*liveRule{}
	for _, r := range rules {
		lr, err := compile(r)
		if err != nil {
			log.Printf("WebSocket rule %d (%q) skipped: %v", r.ID, r.Name, err)
			continue
		}
		compiled[r.EndpointID] = append(compiled[r.EndpointID], lr)
	}
	var live []*liveEndpoint
	for _, e := range endpoints {
		if p, ok := byID[e.ProjectID]; ok {
			live = append(live, &liveEndpoint{e, p, router.NewSocketPath(e.ID, p.Name, e.Path), compiled[e.ID]})
		}
	}
	s.live.Store(&live)

	for _, c := range s.connections(0) {
		if s.endpointOf(c) == nil {
			go c.close(websocket.StatusGoingAway, "This mock was moved or deleted")
		}
	}
	return nil
}

func compile(r Rule) (*liveRule, error) {
	out := &liveRule{Rule: r}
	var err error
	if out.match, err = router.NewMessageRule(r.Conditions, r.MatchMode, r.MatchBody); err != nil || !r.Template {
		return out, err
	}
	if out.body, err = router.ParseTemplate(r.Body, r.Format.contentType()); err != nil {
		return out, err
	}
	for _, m := range r.Messages {
		t, err := router.ParseTemplate(m.Body, r.Format.contentType())
		if err != nil {
			return out, err
		}
		out.messages = append(out.messages, t)
	}
	return out, nil
}

// message returns what the rule's message i says in answer to e.
func (r *liveRule) message(i int, e *router.Event) string {
	if r.messages == nil {
		return r.Messages[i].Body
	}
	return r.messages[i].Render(e)
}

func (s *Server) find(urlPath string) *liveEndpoint {
	var best *liveEndpoint
	for _, e := range *s.live.Load() {
		if e.path.Matches(urlPath) && (best == nil || e.path.MoreSpecific(&best.path)) {
			best = e
		}
	}
	return best
}

// endpointOf returns the current version of a connection's endpoint, or nil
// when it no longer covers the address the app connected to.
func (s *Server) endpointOf(c *conn) *liveEndpoint {
	for _, e := range *s.live.Load() {
		if e.ID == c.endpointID {
			if e.path.Matches(c.handshake.URL.Path) {
				return e
			}
			return nil
		}
	}
	return nil
}

// firstMatch returns the rule to use, or nil, and every rule it tried.
func (e *liveEndpoint) firstMatch(handshake bool, ev *router.Event) (*liveRule, []Check) {
	checks := []Check{}
	for _, r := range e.rules {
		if handshake == (r.On == OnMessage) {
			continue
		}
		reason := r.match.Check(ev)
		checks = append(checks, Check{r.ID, r.Name, reason == "", reason})
		if reason == "" {
			return r, checks
		}
	}
	return nil, checks
}

func hasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for t := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// foreign reports whether a page on another origin is connecting. Browsers
// don't stop that for WebSockets, unlike for HTTP.
func foreign(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	u, err := url.Parse(origin)
	return err != nil || !strings.EqualFold(u.Host, r.Host)
}

// Serve answers r if it opens a WebSocket that is mocked. Otherwise it returns
// false and leaves w untouched.
func (s *Server) Serve(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet || !hasToken(r.Header, "Connection", "upgrade") || !hasToken(r.Header, "Upgrade", "websocket") {
		return false
	}
	e := s.find(r.URL.Path)
	if e == nil {
		return false
	}
	entry := s.log.start(e.ID, r)
	refuse := func(status int, outcome, message string) bool {
		entry.Status, entry.Outcome, entry.Message = status, outcome, message
		s.log.add(entry)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Mocker-Error", outcome)
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": outcome, "message": message}})
		return true
	}

	if !e.project.CORS && foreign(r) {
		return refuse(http.StatusForbidden, OriginRefused,
			"A page on "+r.Header.Get("Origin")+" tried to connect, and the project doesn't allow browser calls from other origins.")
	}
	event := router.NewEvent(r, &e.path, nil)
	rule, checks := e.firstMatch(true, event)
	entry.Checks = checks
	if rule != nil && rule.On == OnRefuse {
		entry.Status, entry.Outcome, entry.Message = rule.Status, Refused, "Refused by “"+rule.Name+"”."
		s.log.add(entry)
		body := rule.Body
		if rule.body != nil {
			body = rule.body.Render(event)
		}
		w.Header().Set("Content-Type", rule.Format.contentType())
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(rule.Status)
		_, _ = w.Write([]byte(body))
		return true
	}
	if !s.reserve() {
		return refuse(http.StatusServiceUnavailable, TooMany, fmt.Sprintf("Mocker keeps at most %d WebSockets open.", maxOpen))
	}
	defer s.release()

	options := &websocket.AcceptOptions{InsecureSkipVerify: true} // the origin was checked above
	// Browsers drop the connection if none of the protocols they offer is chosen.
	if offered, _, _ := strings.Cut(r.Header.Get("Sec-WebSocket-Protocol"), ","); strings.TrimSpace(offered) != "" {
		options.Subprotocols = []string{strings.TrimSpace(offered)}
	}
	ws, err := websocket.Accept(w, r, options)
	if err != nil { // Accept has answered
		entry.Status, entry.Outcome, entry.Message = http.StatusBadRequest, BadHandshake, "The handshake is not valid: "+err.Error()
		s.log.add(entry)
		return true
	}
	entry.Status, entry.Outcome, entry.Open = http.StatusSwitchingProtocols, Connected, true
	s.serve(ws, r, e.ID, s.log.add(entry), rule, event)
	return true
}

func (s *Server) reserve() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy >= maxOpen {
		return false
	}
	s.busy++
	return true
}

func (s *Server) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy--
}

// connections returns an endpoint's open connections, or all for 0.
func (s *Server) connections(endpointID int) []*conn {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*conn
	for _, c := range s.open {
		if endpointID == 0 || c.endpointID == endpointID {
			out = append(out, c)
		}
	}
	return out
}

// send sends a message by hand to one of an endpoint's connections, or to all
// for 0. It returns how many got it.
func (s *Server) send(endpointID int, connection int64, body string, format Format, template bool) (int, error) {
	t, err := router.ParseTemplate(body, format.contentType())
	if template && err != nil {
		return 0, err
	}
	var sent atomic.Int64
	var wg sync.WaitGroup
	for _, c := range s.connections(endpointID) {
		if connection != 0 && c.id != connection {
			continue
		}
		wg.Go(func() {
			text := body
			if template {
				e := s.endpointOf(c)
				if e == nil {
					return
				}
				text = t.Render(router.NewEvent(c.handshake, &e.path, nil))
			}
			if c.write(text, Line{ByHand: true}) == nil {
				sent.Add(1)
			}
		})
	}
	wg.Wait()
	return int(sent.Load()), nil
}
