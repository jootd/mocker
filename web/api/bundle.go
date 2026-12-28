package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/jootd/mocker/bundle"
	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/openapi"
)

type conflict struct{ names []string }

func (e conflict) Error() string {
	if len(e.names) == 1 {
		return e.names[0] + " already exists."
	}
	return strings.Join(e.names, ", ") + " already exist."
}

// attachment is sent as a file download.
type attachment struct {
	name string
	body any
}

func (a attachment) write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", a.name))
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	_ = enc.Encode(a.body)
}

func (a *API) export(ctx context.Context, projects []mocks.Project) (bundle.File, error) {
	out := bundle.File{Mocker: bundle.Version, Projects: []bundle.Project{}}
	responses, err := a.store.AllResponses(ctx)
	if err != nil {
		return out, err
	}
	byEndpoint := map[int][]mocks.Response{}
	for _, p := range responses {
		byEndpoint[p.EndpointID] = append(byEndpoint[p.EndpointID], p)
	}
	for _, p := range projects {
		bp := bundle.Project{Name: p.Name, CORS: p.CORS, Endpoints: []bundle.Endpoint{}}
		endpoints, err := a.store.Endpoints(ctx, p.ID)
		if err != nil {
			return out, err
		}
		for _, e := range endpoints {
			be := bundle.Endpoint{Method: e.Method, Path: e.Path, Responses: []bundle.Response{}}
			for _, r := range byEndpoint[e.ID] {
				be.Responses = append(be.Responses, bundle.FromMock(r))
			}
			bp.Endpoints = append(bp.Endpoints, be)
		}
		out.Projects = append(out.Projects, bp)
	}
	return out, nil
}

func (a *API) exportProject(r *http.Request) (int, any, error) {
	id, err := pathID(r)
	if err != nil {
		return 0, nil, err
	}
	p, err := a.store.Project(r.Context(), id)
	if err != nil {
		return 0, nil, err
	}
	file, err := a.export(r.Context(), []mocks.Project{p})
	return http.StatusOK, attachment{strings.ReplaceAll(p.Name, "/", "-") + ".mocker.json", file}, err
}

func (a *API) exportAll(r *http.Request) (int, any, error) {
	projects, err := a.store.Projects(r.Context())
	if err != nil {
		return 0, nil, err
	}
	file, err := a.export(r.Context(), projects)
	return http.StatusOK, attachment{"mocks.mocker.json", file}, err
}

// checkBundle normalises and validates a whole file before anything is written.
func checkBundle(f *bundle.File) error {
	if f.Mocker != bundle.Version {
		if f.Mocker > bundle.Version {
			return badRequest{"This file was made by a newer Mocker. Update this one to import it."}
		}
		return badRequest{`This isn't a Mocker export: "mocker": 1 is missing.`}
	}
	if len(f.Projects) == 0 {
		return badRequest{"This file has no projects."}
	}
	first := func(where string, problems fields) error {
		for _, k := range slices.Sorted(maps.Keys(problems)) {
			return badRequest{fmt.Sprintf("%s, %s: %s", where, k, problems[k])}
		}
		return nil
	}

	var projects []mocks.Project
	for i := range f.Projects {
		p := &f.Projects[i]
		p.Name = strings.TrimSpace(p.Name)
		if err := first(fmt.Sprintf("Project %q", p.Name), validateProject(p.Name, 0, projects)); err != nil {
			return err
		}
		projects = append(projects, mocks.Project{ID: i + 1, Name: p.Name})

		var endpoints []mocks.Endpoint
		for j := range p.Endpoints {
			e := &p.Endpoints[j]
			req := normalizeEndpoint(mocks.Endpoint{Method: e.Method, Path: e.Path})
			e.Method, e.Path = req.Method, req.Path
			where := fmt.Sprintf("%s: %s %s", p.Name, e.Method, e.Path)
			if err := first(where, validateEndpoint(req, endpoints)); err != nil {
				return err
			}
			req.ID = j + 1
			endpoints = append(endpoints, req)

			for k, r := range e.Responses {
				if err := first(fmt.Sprintf("%s, response %d", where, k+1), validateResponse(r.Mock(), e.Path)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// parseImport reads a Mocker export or an OpenAPI document. Notes say what
// could not be carried over.
func parseImport(raw []byte) (file bundle.File, notes []string, err error) {
	var probe struct {
		Mocker, OpenAPI, Swagger, Projects json.RawMessage
	}
	if json.Unmarshal(raw, &probe) == nil && probe.OpenAPI == nil && probe.Swagger == nil {
		if probe.Mocker == nil && probe.Projects == nil {
			return file, nil, badRequest{"This is neither an OpenAPI document nor a Mocker export."}
		}
		if err := json.Unmarshal(raw, &file); err != nil {
			return file, nil, badRequest{"This isn't a readable Mocker export: " + err.Error()}
		}
		return file, nil, checkBundle(&file)
	}

	p, notes, err := openapi.Convert(raw)
	if errors.Is(err, openapi.ErrNotOpenAPI) {
		return file, nil, badRequest{"This is neither an OpenAPI document nor a Mocker export."}
	}
	if err != nil {
		return file, nil, badRequest{"This file can't be read: " + err.Error() + "."}
	}

	// One odd endpoint shouldn't cost the rest of the spec.
	var kept []bundle.Endpoint
	var seen []mocks.Endpoint
	for _, e := range p.Endpoints {
		req := normalizeEndpoint(mocks.Endpoint{Method: e.Method, Path: e.Path})
		problems := validateEndpoint(req, seen)
		for _, r := range e.Responses {
			maps.Copy(problems, validateResponse(r.Mock(), req.Path))
		}
		if len(problems) > 0 {
			k := slices.Sorted(maps.Keys(problems))[0]
			notes = append(notes, fmt.Sprintf("Skipped %s %s: %s", e.Method, e.Path, problems[k]))
			continue
		}
		req.ID = len(seen) + 1
		seen = append(seen, req)
		kept = append(kept, e)
	}
	if len(kept) == 0 {
		return file, nil, badRequest{"This OpenAPI document has no endpoints to import. " + strings.Join(notes, " ")}
	}
	p.Endpoints = kept
	return bundle.File{Mocker: bundle.Version, Projects: []bundle.Project{p}}, notes, nil
}

type importResult struct {
	Projects []projectJSON `json:"projects"`
	Notes    []string      `json:"notes"`
}

// importRaw adds the projects in a file. When a name is taken the caller
// decides: "replace" overwrites it, "copy" adds it as name-2.
func (a *API) importRaw(ctx context.Context, raw []byte, existing string) (importResult, error) {
	var out importResult
	file, notes, err := parseImport(raw)
	if err != nil {
		return out, err
	}
	all, err := a.store.Projects(ctx)
	if err != nil {
		return out, err
	}
	taken := map[string]bool{}
	for _, p := range all {
		taken[p.Name] = true
	}
	var clashes []string
	for _, p := range file.Projects {
		if taken[p.Name] {
			clashes = append(clashes, p.Name)
		}
	}
	if len(clashes) > 0 {
		switch existing {
		case "replace":
		case "copy":
			renameTaken(file.Projects, taken)
		default:
			return out, conflict{clashes}
		}
	}

	var trees []mocks.Tree
	for _, p := range file.Projects {
		trees = append(trees, p.Tree())
	}
	ids, err := a.store.Import(ctx, trees)
	if err != nil {
		return out, err
	}
	out.Notes = append([]string{}, notes...)
	for i, id := range ids {
		p := file.Projects[i]
		out.Projects = append(out.Projects, projectJSON{ID: id, Name: p.Name, CORS: p.CORS, Endpoints: len(p.Endpoints)})
	}
	return out, nil
}

// renameTaken gives clashing projects the first free name-2, name-3 and so on.
func renameTaken(projects []bundle.Project, taken map[string]bool) {
	names := maps.Clone(taken)
	for _, p := range projects {
		names[p.Name] = true
	}
	for i := range projects {
		p := &projects[i]
		if !taken[p.Name] {
			continue
		}
		base := p.Name
		for n := 2; names[p.Name]; n++ {
			p.Name = fmt.Sprintf("%s-%d", base, n)
		}
		names[p.Name] = true
	}
}

func (a *API) importFile(r *http.Request) (int, any, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return 0, nil, badRequest{"This is larger than the 16 MB limit."}
	}
	out, err := a.importRaw(r.Context(), raw, r.URL.Query().Get("existing"))
	return http.StatusCreated, out, err
}
