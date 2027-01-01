package socket

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/web/api"
)

const maxBody = 16 << 20

// problem is an error the person can do something about.
type problem struct {
	status  int
	message string
	fields  fields
}

func (p problem) Error() string { return p.message }

func bad(message string) error { return problem{http.StatusBadRequest, message, nil} }

func invalid(f fields) error {
	if len(f) == 0 {
		return nil
	}
	return problem{http.StatusUnprocessableEntity, "Some fields need attention.", f}
}

type ruleJSON struct {
	Rule
	// Rev changes with the content. Sent back with an update, it guards against
	// overwriting what someone else saved in the meantime.
	Rev string `json:"rev"`
}

func withRev(r Rule) ruleJSON {
	raw, _ := json.Marshal(r.Content)
	sum := sha256.Sum256(raw)
	return ruleJSON{r, hex.EncodeToString(sum[:8])}
}

type endpointJSON struct {
	Endpoint
	Rules []ruleJSON `json:"rules"`
}

type handler func(r *http.Request, id int) (any, error)

// API is for the admin UI. The caller checks the login.
func (s *Server) API() http.Handler {
	mux := http.NewServeMux()
	read := func(pattern string, h handler) { mux.HandleFunc(pattern, s.handle(h, false)) }
	write := func(pattern string, h handler) { mux.HandleFunc(pattern, s.handle(h, true)) }

	read("GET /projects/{id}/endpoints", s.listEndpoints)
	write("POST /projects/{id}/endpoints", s.createEndpoint)
	read("GET /projects/{id}/export", s.exportProject)
	write("POST /projects/{id}/import", s.importProject)
	read("POST /projects/{id}/convert", s.convertFile)

	read("GET /endpoints/{id}", s.getEndpoint)
	write("PUT /endpoints/{id}", s.updateEndpoint)
	write("DELETE /endpoints/{id}", s.deleteEndpoint)
	write("POST /endpoints/{id}/rules", s.createRule)
	write("PUT /endpoints/{id}/rules/order", s.reorderRules)
	write("PUT /rules/{id}", s.updateRule)
	write("POST /rules/{id}/duplicate", s.duplicateRule)
	write("DELETE /rules/{id}", s.deleteRule)

	read("GET /endpoints/{id}/connections", s.listConnections)
	read("DELETE /endpoints/{id}/connections", s.clearConnections)
	read("POST /endpoints/{id}/send", s.sendNow)
	read("GET /connections/{id}", s.getConnection)
	write("POST /connections/{id}/reply", s.replyFromLog)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusNotFound, map[string]any{"message": "No such API route.", "fields": nil})
	})
	return mux
}

func (s *Server) handle(h handler, changes bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Rejects what a form on another site could send.
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			if ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";"); !strings.EqualFold(strings.TrimSpace(ct), "application/json") {
				reply(w, http.StatusUnsupportedMediaType, map[string]any{"message": "Send Content-Type: application/json.", "fields": nil})
				return
			}
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		id, err := strconv.Atoi(r.PathValue("id"))
		var body any
		if err != nil {
			err = bad("The id in the URL must be a number.")
		} else {
			body, err = h(r, id)
		}
		if err == nil && changes {
			// The change is stored, so finish going live even if the client left.
			err = s.reload(context.WithoutCancel(r.Context()))
		}

		var p problem
		switch {
		case err == nil:
		case errors.As(err, &p):
			reply(w, p.status, map[string]any{"message": p.message, "fields": p.fields})
			return
		case errors.Is(err, sql.ErrNoRows):
			reply(w, http.StatusNotFound, map[string]any{"message": "This no longer exists. It may have been deleted.", "fields": nil})
			return
		default:
			log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
			reply(w, http.StatusInternalServerError, map[string]any{"message": "Something went wrong on the server. See its log for details.", "fields": nil})
			return
		}
		switch {
		case body == nil:
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost:
			reply(w, http.StatusCreated, body)
		default:
			reply(w, http.StatusOK, body)
		}
	}
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func readAll(r *http.Request) ([]byte, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, bad("This is larger than the 16 MB limit.")
	}
	return raw, nil
}

func decode(r *http.Request, v any) error {
	raw, err := readAll(r)
	if err != nil {
		return err
	}
	if json.Unmarshal(raw, v) != nil {
		return bad("The request body is not valid JSON.")
	}
	return nil
}

func (s *Server) listEndpoints(r *http.Request, id int) (any, error) {
	if _, err := s.projects.Project(r.Context(), id); err != nil {
		return nil, err
	}
	list, err := s.store.endpoints(r.Context(), id)
	return append([]Endpoint{}, list...), err
}

func (s *Server) createEndpoint(r *http.Request, id int) (any, error) {
	var in struct{ Path string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if _, err := s.projects.Project(r.Context(), id); err != nil {
		return nil, err
	}
	siblings, err := s.store.endpoints(r.Context(), id)
	if err != nil {
		return nil, err
	}
	e := Endpoint{ProjectID: id, Path: api.NormalizePath(in.Path)}
	if err := invalid(checkEndpoint(e, siblings)); err != nil {
		return nil, err
	}
	ids, err := s.store.put(r.Context(), branch{e, []Content{echo()}})
	if err != nil {
		return nil, err
	}
	e.ID = ids[0]
	return e, nil
}

func (s *Server) getEndpoint(r *http.Request, id int) (any, error) {
	e, err := s.store.endpoint(r.Context(), id)
	if err != nil {
		return nil, err
	}
	rules, err := s.store.rules(r.Context(), id)
	out := endpointJSON{e, []ruleJSON{}}
	for _, r := range rules {
		out.Rules = append(out.Rules, withRev(r))
	}
	return out, err
}

func (s *Server) updateEndpoint(r *http.Request, id int) (any, error) {
	var in struct{ Path string }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	e, err := s.store.endpoint(r.Context(), id)
	if err != nil {
		return nil, err
	}
	siblings, err := s.store.endpoints(r.Context(), e.ProjectID)
	if err != nil {
		return nil, err
	}
	rules, err := s.store.rules(r.Context(), id)
	if err != nil {
		return nil, err
	}
	e.Path = api.NormalizePath(in.Path)
	if err := invalid(checkEndpoint(e, siblings)); err != nil {
		return nil, err
	}
	if err := invalid(checkParamsInUse(e.Path, rules)); err != nil {
		return nil, err
	}
	return e, s.store.saveEndpoint(r.Context(), e)
}

func (s *Server) deleteEndpoint(r *http.Request, id int) (any, error) {
	return nil, s.store.removeEndpoint(r.Context(), id)
}

func (s *Server) savedRule(ctx context.Context, id int) (any, error) {
	r, err := s.store.rule(ctx, id)
	return withRev(r), err
}

// readRule reads a rule from a request, and the rev it was based on.
func readRule(r *http.Request, base Content) (Content, string, error) {
	var given map[string]json.RawMessage
	if err := decode(r, &given); err != nil {
		return base, "", err
	}
	var rev string
	_ = json.Unmarshal(given["rev"], &rev)
	delete(given, "rev")
	delete(given, "id")
	raw, err := json.Marshal(given)
	if err != nil {
		return base, "", err
	}
	c, err := readContent(raw, base)
	if err != nil {
		return base, "", bad(err.Error())
	}
	c.Name = strings.TrimSpace(c.Name)
	return c, rev, nil
}

func (s *Server) createRule(r *http.Request, id int) (any, error) {
	e, err := s.store.endpoint(r.Context(), id)
	if err != nil {
		return nil, err
	}
	c, _, err := readRule(r, blank())
	if err != nil {
		return nil, err
	}
	if err := invalid(checkRule(c, e.Path)); err != nil {
		return nil, err
	}
	ruleID, err := s.store.addRule(r.Context(), id, c)
	if err != nil {
		return nil, err
	}
	return s.savedRule(r.Context(), ruleID)
}

func (s *Server) updateRule(r *http.Request, id int) (any, error) {
	old, err := s.store.rule(r.Context(), id)
	if err != nil {
		return nil, err
	}
	e, err := s.store.endpoint(r.Context(), old.EndpointID)
	if err != nil {
		return nil, err
	}
	rev := withRev(old).Rev
	c, basedOn, err := readRule(r, old.Content)
	if err != nil {
		return nil, err
	}
	if basedOn != "" && basedOn != rev {
		return nil, problem{http.StatusConflict, "Someone else saved this rule while you were editing it.", nil}
	}
	if err := invalid(checkRule(c, e.Path)); err != nil {
		return nil, err
	}
	old.Content = c
	if err := s.store.saveRule(r.Context(), old); err != nil {
		return nil, err
	}
	return s.savedRule(r.Context(), id)
}

func (s *Server) duplicateRule(r *http.Request, id int) (any, error) {
	copyID, err := s.store.copyRule(r.Context(), id)
	if err != nil {
		return nil, err
	}
	return s.savedRule(r.Context(), copyID)
}

func (s *Server) deleteRule(r *http.Request, id int) (any, error) {
	return nil, s.store.removeRule(r.Context(), id)
}

func (s *Server) reorderRules(r *http.Request, id int) (any, error) {
	var in struct{ IDs []int }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	rules, err := s.store.rules(r.Context(), id)
	if err != nil {
		return nil, err
	}
	var current []int
	for _, r := range rules {
		current = append(current, r.ID)
	}
	slices.Sort(current)
	if !slices.Equal(current, slices.Sorted(slices.Values(in.IDs))) {
		return nil, bad("The list of rules changed in the meantime. Reload and try again.")
	}
	return nil, s.store.arrange(r.Context(), id, in.IDs)
}

func (s *Server) listConnections(r *http.Request, id int) (any, error) { return s.log.list(id), nil }

func (s *Server) clearConnections(r *http.Request, id int) (any, error) {
	s.log.clear(id)
	return nil, nil
}

func (s *Server) getConnection(r *http.Request, id int) (any, error) {
	d, ok := s.log.get(int64(id))
	if !ok {
		return nil, sql.ErrNoRows
	}
	return d, nil
}

// convertFile shows what another kind of file would become. It stores nothing.
func (s *Server) convertFile(r *http.Request, id int) (any, error) {
	raw, err := readAll(r)
	if err != nil {
		return nil, err
	}
	if _, err := s.projects.Project(r.Context(), id); err != nil {
		return nil, err
	}
	return convert(raw, r.URL.Query().Get("side") == "app")
}

type sendRequest struct {
	Body       string `json:"body"`
	Format     Format `json:"format"`
	Template   bool   `json:"template"`
	Connection int64  `json:"connection"` // 0 for all
}

func (s *Server) sendByHand(ctx context.Context, endpointID int, in sendRequest) (int, error) {
	e, err := s.store.endpoint(ctx, endpointID)
	if err != nil {
		return 0, err
	}
	if in.Format != JSON && in.Format != Text {
		return 0, invalid(fields{"format": "Choose json or text."})
	}
	if problem := checkBody(in.Body, in.Format, in.Template, e.Path); problem != "" {
		return 0, invalid(fields{"body": problem})
	}
	sent, err := s.send(endpointID, in.Connection, in.Body, in.Format, in.Template)
	switch {
	case err != nil || sent > 0:
		return sent, err
	case in.Connection != 0:
		return 0, problem{http.StatusConflict, "This connection is closed.", nil}
	}
	return 0, problem{http.StatusConflict, "Nobody is connected right now.", nil}
}

func (s *Server) sendNow(r *http.Request, id int) (any, error) {
	in := sendRequest{Format: JSON, Template: true}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	sent, err := s.sendByHand(r.Context(), id, in)
	return map[string]int{"sent": sent}, err
}

// replyFromLog adds a rule for a logged message that no rule matched.
func (s *Server) replyFromLog(r *http.Request, id int) (any, error) {
	var in struct{ Line int }
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	d, ok := s.log.get(int64(id))
	if !ok {
		return nil, sql.ErrNoRows
	}
	i := slices.IndexFunc(d.Lines, func(l Line) bool { return l.ID == in.Line && l.Incoming })
	if i < 0 {
		return nil, bad("This message is no longer in the log.")
	}
	l := d.Lines[i]
	if l.Binary || l.Truncated {
		return nil, bad("This message was not kept in full, so a rule can't match it.")
	}
	if _, err := s.store.endpoint(r.Context(), d.EndpointID); err != nil {
		return nil, err
	}
	ruleID, err := s.store.addRule(r.Context(), d.EndpointID, ruleFor(l.Body))
	if err != nil {
		return nil, err
	}
	return s.savedRule(r.Context(), ruleID)
}

func ruleFor(message string) Content {
	c := blank()
	c.Name, c.MatchMode, c.MatchBody = "From the log", mocks.MatchExact, message
	c.Messages = mocks.List[Message]{{Body: "{}"}}
	// Apps name their messages with a type field; matching on that alone is more
	// useful than on one message's exact values.
	var typed struct{ Type *string }
	if json.Unmarshal([]byte(message), &typed) == nil && typed.Type != nil {
		c.Name, c.MatchMode, c.MatchBody = "On "+*typed.Type, mocks.MatchAny, ""
		c.Conditions = mocks.List[mocks.Condition]{{Source: mocks.SourceBody, Name: "type", Op: mocks.OpEquals, Value: *typed.Type}}
		if r := []rune(c.Name); len(r) > 25 { // names are limited to 100 bytes
			c.Name = string(r[:24]) + "…"
		}
	}
	return c
}
