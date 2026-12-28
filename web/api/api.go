// Package api is the JSON API behind the admin UI.
package api

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/reqlog"
)

const maxBody = 16 << 20

type API struct {
	store  *mocks.Store
	log    *reqlog.Log
	reload func(context.Context) error
}

// New returns the API. reload is called after every change to put it live.
func New(store *mocks.Store, requests *reqlog.Log, reload func(context.Context) error) *API {
	return &API{store: store, log: requests, reload: reload}
}

type projectJSON struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	CORS      bool   `json:"cors"`
	Endpoints int    `json:"endpoints"`
}

type endpointJSON struct {
	ID        int    `json:"id"`
	ProjectID int    `json:"projectId"`
	Method    string `json:"method"`
	Path      string `json:"path"`
}

type responseJSON struct {
	ID          int               `json:"id"`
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
	// Rev changes with the content. Sent back with an update, it guards against
	// overwriting what someone else saved in the meantime.
	Rev string `json:"rev,omitempty"`
}

func toEndpointJSON(r mocks.Endpoint) endpointJSON {
	return endpointJSON{ID: r.ID, ProjectID: r.ProjectID, Method: r.Method, Path: r.Path}
}

func toResponseJSON(p mocks.Response) responseJSON {
	j := responseJSON{p.ID, p.Name, p.Conditions, p.MatchMode, p.MatchBody, p.Status, p.ContentType, p.Headers, p.Body, p.Template, p.DelayMs, ""}
	raw, _ := json.Marshal(j)
	sum := sha256.Sum256(raw)
	j.Rev = hex.EncodeToString(sum[:8])
	return j
}

func (j responseJSON) apply(p mocks.Response) mocks.Response {
	p.Name = strings.TrimSpace(j.Name)
	p.Conditions, p.MatchMode, p.MatchBody = j.Conditions, j.MatchMode, j.MatchBody
	p.Status, p.ContentType = j.Status, strings.TrimSpace(j.ContentType)
	p.Headers, p.Body, p.Template, p.DelayMs = j.Headers, j.Body, j.Template, j.DelayMs
	return p
}

// invalid is a validation failure shown next to the inputs.
type invalid struct{ fields fields }

func (invalid) Error() string { return "Some fields need attention." }

type badRequest struct{ message string }

func (e badRequest) Error() string { return e.message }

type stale struct{}

func (stale) Error() string { return "Someone else saved this response while you were editing it." }

type handler func(r *http.Request) (status int, body any, err error)

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	// write marks a handler whose change must go live before it is confirmed.
	read := func(pattern string, h handler) { mux.HandleFunc(pattern, a.serve(h, false)) }
	write := func(pattern string, h handler) { mux.HandleFunc(pattern, a.serve(h, true)) }

	read("GET /projects", a.listProjects)
	write("POST /projects", a.createProject)
	write("PUT /projects/{id}", a.updateProject)
	write("DELETE /projects/{id}", a.deleteProject)

	read("GET /projects/{id}/endpoints", a.listEndpoints)
	write("POST /projects/{id}/endpoints", a.createEndpoint)
	read("GET /endpoints/{id}", a.getEndpoint)
	write("PUT /endpoints/{id}", a.updateEndpoint)
	write("DELETE /endpoints/{id}", a.deleteEndpoint)

	write("POST /endpoints/{id}/responses", a.createResponse)
	write("PUT /endpoints/{id}/responses/order", a.reorderResponses)
	write("PUT /responses/{id}", a.updateResponse)
	write("POST /responses/{id}/duplicate", a.duplicateResponse)
	write("DELETE /responses/{id}", a.deleteResponse)

	read("GET /export", a.exportAll)
	read("GET /projects/{id}/export", a.exportProject)
	write("POST /import", a.importFile)

	read("GET /projects/{id}/log", a.listLog)
	read("DELETE /projects/{id}/log", a.clearLog)
	read("GET /log/{id}", a.getLogEntry)
	write("POST /log/{id}/mock", a.mockFromLog)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "No such API route.", nil)
	})
	return jsonOnly(mux)
}

func (a *API) serve(h handler, changes bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		status, body, err := h(r)

		var inv invalid
		var bad badRequest
		var clash conflict
		switch {
		case err == nil:
		case errors.As(err, &inv):
			writeError(w, http.StatusUnprocessableEntity, inv.Error(), inv.fields)
			return
		case errors.As(err, &bad):
			writeError(w, http.StatusBadRequest, bad.message, nil)
			return
		case errors.As(err, &clash):
			writeError(w, http.StatusConflict, clash.Error(), nil)
			return
		case errors.Is(err, stale{}):
			writeError(w, http.StatusConflict, err.Error(), nil)
			return
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "This no longer exists. It may have been deleted.", nil)
			return
		default:
			log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
			writeError(w, http.StatusInternalServerError, "Something went wrong on the server. See its log for details.", nil)
			return
		}

		if changes {
			// The change is stored, so finish going live even if the client left.
			if err := a.reload(context.WithoutCancel(r.Context())); err != nil {
				log.Printf("reload after %s %s: %v", r.Method, r.URL.Path, err)
				writeError(w, http.StatusInternalServerError, "Saved, but the change could not be put live. See the server log.", nil)
				return
			}
		}
		if file, ok := body.(attachment); ok {
			file.write(w)
			return
		}
		writeJSON(w, status, body)
	}
}

func (a *API) listProjects(r *http.Request) (int, any, error) {
	projects, err := a.store.Projects(r.Context())
	if err != nil {
		return 0, nil, err
	}
	endpoints, err := a.store.AllEndpoints(r.Context())
	if err != nil {
		return 0, nil, err
	}
	count := map[int]int{}
	for _, e := range endpoints {
		count[e.ProjectID]++
	}
	out := make([]projectJSON, 0, len(projects))
	for _, p := range projects {
		out = append(out, projectJSON{p.ID, p.Name, p.CORS, count[p.ID]})
	}
	return http.StatusOK, out, nil
}

func (a *API) createProject(r *http.Request) (int, any, error) {
	var in projectJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	name := strings.TrimSpace(in.Name)
	all, err := a.store.Projects(r.Context())
	if err != nil {
		return 0, nil, err
	}
	if f := validateProject(name, 0, all); len(f) > 0 {
		return 0, nil, invalid{f}
	}
	id, err := a.store.AddProject(r.Context(), mocks.Project{Name: name, CORS: in.CORS})
	return http.StatusCreated, projectJSON{ID: id, Name: name, CORS: in.CORS}, err
}

func (a *API) updateProject(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	var in projectJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	p, err := a.store.Project(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	name := strings.TrimSpace(in.Name)
	// Names from older databases may break today's rules; let them stay.
	if name != p.Name {
		all, err := a.store.Projects(r.Context())
		if err != nil {
			return 0, nil, err
		}
		if f := validateProject(name, id, all); len(f) > 0 {
			return 0, nil, invalid{f}
		}
	}
	p.Name, p.CORS = name, in.CORS
	return http.StatusOK, projectJSON{ID: id, Name: p.Name, CORS: p.CORS}, a.store.SaveProject(r.Context(), p)
}

func (a *API) deleteProject(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.store.RemoveProject(r.Context(), id)
}

func (a *API) listEndpoints(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	if _, err := a.store.Project(r.Context(), id); err != nil {
		return 0, nil, err
	}
	reqs, err := a.store.Endpoints(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	out := make([]endpointJSON, 0, len(reqs))
	for _, e := range reqs {
		out = append(out, toEndpointJSON(e))
	}
	return http.StatusOK, out, nil
}

func normalizeEndpoint(e mocks.Endpoint) mocks.Endpoint {
	e.Method = strings.ToUpper(strings.TrimSpace(e.Method))
	e.Path = "/" + strings.TrimLeft(strings.TrimSpace(e.Path), "/")
	return e
}

// checkEndpoint normalises and validates in against the rest of its project.
func (a *API) checkEndpoint(ctx context.Context, e mocks.Endpoint) (mocks.Endpoint, error) {
	e = normalizeEndpoint(e)
	siblings, err := a.store.Endpoints(ctx, e.ProjectID)
	if err != nil {
		return e, err
	}
	if f := validateEndpoint(e, siblings); len(f) > 0 {
		return e, invalid{f}
	}
	return e, nil
}

func (a *API) createEndpoint(r *http.Request) (int, any, error) {
	ctx := r.Context()
	projectID, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	var in endpointJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	if _, err := a.store.Project(ctx, projectID); err != nil {
		return 0, nil, err
	}
	e, err := a.checkEndpoint(ctx, mocks.Endpoint{ProjectID: projectID, Method: in.Method, Path: in.Path})
	if err != nil {
		return 0, nil, err
	}
	if e.ID, _, err = a.store.AddEndpoint(ctx, e, mocks.Default()); err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, toEndpointJSON(e), nil
}

func (a *API) getEndpoint(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	e, err := a.store.Endpoint(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	responses, err := a.store.Responses(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	out := struct {
		endpointJSON
		Responses []responseJSON `json:"responses"`
	}{toEndpointJSON(e), make([]responseJSON, 0, len(responses))}
	for _, p := range responses {
		out.Responses = append(out.Responses, toResponseJSON(p))
	}
	return http.StatusOK, out, nil
}

func (a *API) updateEndpoint(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	var in endpointJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	e, err := a.store.Endpoint(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	e.Method, e.Path = in.Method, in.Path
	if e, err = a.checkEndpoint(r.Context(), e); err != nil {
		return 0, nil, err
	}
	responses, err := a.store.Responses(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	if f := validateParamsInUse(e.Path, responses); len(f) > 0 {
		return 0, nil, invalid{f}
	}
	return http.StatusOK, toEndpointJSON(e), a.store.SaveEndpoint(r.Context(), e)
}

func (a *API) deleteEndpoint(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.store.RemoveEndpoint(r.Context(), id)
}

func (a *API) savedResponse(ctx context.Context, status, id int) (int, any, error) {
	p, err := a.store.Response(ctx, id)
	return status, toResponseJSON(p), err
}

func (a *API) createResponse(r *http.Request) (int, any, error) {
	endpointID, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	var in responseJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	e, err := a.store.Endpoint(r.Context(), endpointID)
	if err != nil {
		return 0, nil, err
	}
	p := in.apply(mocks.Response{EndpointID: endpointID})
	if f := validateResponse(p, e.Path); len(f) > 0 {
		return 0, nil, invalid{f}
	}
	id, err := a.store.AddResponse(r.Context(), p)
	if err != nil {
		return 0, nil, err
	}
	return a.savedResponse(r.Context(), http.StatusCreated, id)
}

func (a *API) updateResponse(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	var in responseJSON
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	p, err := a.store.Response(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	e, err := a.store.Endpoint(r.Context(), p.EndpointID)
	if err != nil {
		return 0, nil, err
	}
	if in.Rev != "" && in.Rev != toResponseJSON(p).Rev {
		return 0, nil, stale{}
	}
	p = in.apply(p)
	if f := validateResponse(p, e.Path); len(f) > 0 {
		return 0, nil, invalid{f}
	}
	if err := a.store.SaveResponse(r.Context(), p); err != nil {
		return 0, nil, err
	}
	return a.savedResponse(r.Context(), http.StatusOK, id)
}

func (a *API) duplicateResponse(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	newID, err := a.store.CopyResponse(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	return a.savedResponse(r.Context(), http.StatusCreated, newID)
}

func (a *API) deleteResponse(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.store.RemoveResponse(r.Context(), id)
}

func (a *API) reorderResponses(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	var in struct {
		IDs []int `json:"ids"`
	}
	if err := decode(r, &in); err != nil {
		return 0, nil, err
	}
	responses, err := a.store.Responses(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	var current []int
	for _, p := range responses {
		current = append(current, p.ID)
	}
	slices.Sort(current)
	if !slices.Equal(current, slices.Sorted(slices.Values(in.IDs))) {
		return 0, nil, badRequest{"The list of responses changed in the meantime. Reload and try again."}
	}
	return http.StatusNoContent, nil, a.store.Arrange(r.Context(), id, in.IDs)
}

func pathID(r *http.Request) (int, error) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		return 0, badRequest{"The id in the URL must be a number."}
	}
	return id, nil
}

func decode(r *http.Request, v any) error {
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return badRequest{"This is larger than the 16 MB limit."}
		}
		return badRequest{"The request body is not valid JSON."}
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	if body == nil {
		w.WriteHeader(status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, message string, f fields) {
	writeJSON(w, status, map[string]any{"message": message, "fields": f})
}
