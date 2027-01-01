package socket

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/jootd/mocker/router"
)

const (
	maxMessage = 1 << 20
	maxWaiting = 64 // answers with a delay, per connection
	writeLimit = 10 * time.Second
	pingEvery  = 30 * time.Second // also keeps proxies from giving up
)

type closing struct {
	code   websocket.StatusCode
	reason string
}

type conn struct {
	s          *Server
	ws         *websocket.Conn
	id         int64
	endpointID int
	handshake  *http.Request
	ctx        context.Context // ends with the connection
	ended      atomic.Pointer[closing]

	// Used by the reading goroutine only.
	waiting   chan struct{}
	repeating map[int]*run // by rule id
}

// run is a repeating rule at work.
type run struct {
	stop context.CancelFunc
	done chan struct{}
}

// serve returns when the connection has ended.
func (s *Server) serve(ws *websocket.Conn, r *http.Request, endpointID int, id int64, greeting *liveRule, event *router.Event) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(s.ctx))
	defer cancel()
	c := &conn{s: s, ws: ws, id: id, endpointID: endpointID, handshake: r, ctx: ctx,
		waiting: make(chan struct{}, maxWaiting), repeating: map[int]*run{}}
	ws.SetReadLimit(maxMessage)

	s.mu.Lock()
	s.open[id] = c
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.open, id)
		s.mu.Unlock()
	}()
	stop := context.AfterFunc(s.ctx, func() { c.close(websocket.StatusGoingAway, "Mocker is shutting down") })
	defer stop()
	go c.ping()

	// Closes what a reload missed because it ran before s.open was set.
	if s.endpointOf(c) == nil {
		go c.close(websocket.StatusGoingAway, "This mock was moved or deleted")
	} else if greeting != nil {
		c.answer(greeting, event)
	}
	for {
		kind, data, err := ws.Read(ctx)
		if err != nil {
			c.logEnd(err)
			ws.CloseNow()
			return
		}
		c.receive(data, kind == websocket.MessageBinary)
	}
}

func (c *conn) logEnd(err error) {
	var byApp websocket.CloseError
	switch ours := c.ended.Load(); {
	case ours != nil:
		c.s.log.end(c.id, int(ours.code), ours.reason, "mocker")
	case errors.Is(err, websocket.ErrMessageTooBig):
		c.s.log.end(c.id, int(websocket.StatusMessageTooBig), "The app sent a message larger than 1 MB", "mocker")
	case errors.As(err, &byApp):
		c.s.log.end(c.id, int(byApp.Code), byApp.Reason, "app")
	default:
		c.s.log.end(c.id, 0, "", "")
	}
}

func (c *conn) ping() {
	tick := time.NewTicker(pingEvery)
	defer tick.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-tick.C:
		}
		ctx, cancel := context.WithTimeout(c.ctx, writeLimit)
		err := c.ws.Ping(ctx)
		cancel()
		if err != nil {
			c.ws.CloseNow()
			return
		}
	}
}

func (c *conn) receive(data []byte, binary bool) {
	e := c.s.endpointOf(c)
	if e == nil {
		return // being closed
	}
	event := router.NewEvent(c.handshake, &e.path, data)
	rule, checks := e.firstMatch(false, event)
	if rule == nil {
		c.s.log.line(c.id, data, binary, Line{Incoming: true, Checks: checks})
		return
	}
	c.s.log.line(c.id, data, binary, Line{Incoming: true, RuleID: rule.ID, Rule: rule.Name})
	c.answer(rule, event)
}

// answer does what rule says. Messages before the first delay are sent here,
// so that quick answers leave in the order the questions came in.
func (c *conn) answer(rule *liveRule, event *router.Event) {
	repeats := rule.RepeatMs > 0
	ctx, stop := context.WithCancel(c.ctx)
	r := &run{stop, make(chan struct{})}
	if old := c.repeating[rule.ID]; old != nil {
		// Triggered again: start over instead of sending everything twice.
		old.stop()
		<-old.done
		delete(c.repeating, rule.ID)
	}
	if repeats {
		c.repeating[rule.ID] = r
	}

	next := 0
	for next < len(rule.Messages) && rule.Messages[next].DelayMs == 0 {
		if c.say(rule, next, event) != nil {
			break // the connection is gone, which the rest will notice
		}
		next++
	}
	if next == len(rule.Messages) && !repeats {
		stop()
		if rule.CloseCode != 0 {
			// Not here: closing waits for the app, and reading must go on for that.
			go c.close(websocket.StatusCode(rule.CloseCode), rule.CloseReason)
		}
		return
	}
	if !repeats {
		select {
		case c.waiting <- struct{}{}:
		case <-c.ctx.Done():
			stop()
			return
		}
	}
	go func() {
		defer close(r.done)
		defer stop()
		finished := c.rest(ctx, rule, next, event)
		if !repeats {
			<-c.waiting
			if finished && rule.CloseCode != 0 {
				c.close(websocket.StatusCode(rule.CloseCode), rule.CloseReason)
			}
			return
		}
		for finished && pause(ctx, rule.RepeatMs) {
			// Edits show up in the next round.
			if rule = c.current(rule); rule == nil {
				return
			}
			finished = c.rest(ctx, rule, 0, event)
		}
	}()
}

// current returns the live version of a repeating rule, or nil when it is gone
// or no longer repeats.
func (c *conn) current(rule *liveRule) *liveRule {
	e := c.s.endpointOf(c)
	if e == nil {
		return nil
	}
	for _, r := range e.rules {
		if r.ID == rule.ID && r.On == rule.On && r.RepeatMs > 0 {
			return r
		}
	}
	return nil
}

// rest sends the messages from next on. It reports whether all were sent.
func (c *conn) rest(ctx context.Context, rule *liveRule, next int, event *router.Event) bool {
	for i := next; i < len(rule.Messages); i++ {
		if !pause(ctx, rule.Messages[i].DelayMs) || c.say(rule, i, event) != nil {
			return false
		}
	}
	return true
}

func pause(ctx context.Context, ms int) bool {
	if ms > 0 {
		timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	return ctx.Err() == nil
}

func (c *conn) say(rule *liveRule, i int, event *router.Event) error {
	return c.write(rule.message(i, event), Line{RuleID: rule.ID, Rule: rule.Name})
}

func (c *conn) write(text string, line Line) error {
	text = strings.ToValidUTF8(text, "\uFFFD") // apps must drop the connection otherwise
	ctx, cancel := context.WithTimeout(c.ctx, writeLimit)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, []byte(text)); err != nil {
		return err
	}
	c.s.log.line(c.id, []byte(text), false, line)
	return nil
}

// close says goodbye and waits for the app to do the same, for a few seconds.
func (c *conn) close(code websocket.StatusCode, reason string) {
	if c.ended.CompareAndSwap(nil, &closing{code, reason}) {
		_ = c.ws.Close(code, reason)
	}
}
