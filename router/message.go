package router

// This file lets package socket use the HTTP matching for WebSocket messages.
// Nothing else depends on it.

import (
	"net/http"
	"strings"

	"github.com/jootd/mocker/mocks"
)

// SocketPath is a path that WebSockets connect to.
type SocketPath struct{ route route }

func NewSocketPath(endpointID int, project, path string) SocketPath {
	rt := route{id: endpointID}
	for _, s := range splitPath(project) {
		rt.segments = append(rt.segments, segment{text: s})
	}
	for _, s := range splitPath(path) {
		rt.segments = append(rt.segments, segment{text: s, param: IsParam(s)})
	}
	return SocketPath{rt}
}

func (p *SocketPath) Matches(urlPath string) bool { return p.route.matches(splitPath(urlPath)) }

// MoreSpecific compares two paths that match the same URL.
func (p *SocketPath) MoreSpecific(o *SocketPath) bool { return p.route.moreSpecific(&o.route) }

// Event is a message together with the handshake of its connection: the
// message is the body, everything else comes from the handshake.
type Event struct{ facts facts }

// NewEvent needs a handshake that matches p. message is nil at the handshake.
func NewEvent(handshake *http.Request, p *SocketPath, message []byte) *Event {
	return &Event{facts{
		query: handshake.URL.Query(), header: handshake.Header, host: handshake.Host,
		params: p.route.params(handshake.URL.Path), method: handshake.Method, body: message,
	}}
}

// MessageRule is the compiled part of a rule that looks at an Event.
type MessageRule struct{ rule rule }

func NewMessageRule(conditions []mocks.Condition, mode mocks.MatchMode, body string) (*MessageRule, error) {
	match, err := newMatcher(mode, body)
	if err != nil {
		return nil, err
	}
	compiled, err := newConditions(conditions)
	if err != nil {
		return nil, err
	}
	return &MessageRule{rule{conditions: compiled, match: match, response: mocks.Response{MatchMode: mode, MatchBody: body}}}, nil
}

var aboutMessages = strings.NewReplacer(
	"The request has no body.", "The message is empty.",
	"the request has no body.", "the message is empty.",
	"The request body is not valid JSON.", "The message is not valid JSON.",
	"the body is not JSON or a form.", "the message is not JSON.",
)

// Check returns why the rule does not match, or "" when it does.
func (r *MessageRule) Check(e *Event) string {
	reason := r.rule.check(&e.facts)
	// Only whole sentences of our own, so quoted values stay as they are.
	for _, end := range []string{"The request has no body.", "the request has no body.", "The request body is not valid JSON.", "the body is not JSON or a form."} {
		if head, ok := strings.CutSuffix(reason, end); ok {
			return head + aboutMessages.Replace(end)
		}
	}
	return reason
}

// Render fills in the placeholders.
func (t *Template) Render(e *Event) string { return t.render(&e.facts) }
