package socket

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/jootd/mocker/web/api"
)

const fileVersion = 1

// file is the export format. Like the one for HTTP mocks, which it is kept
// apart from, it has no ids or timestamps.
type file struct {
	Version   int            `json:"mockerSockets"`
	Endpoints []fileEndpoint `json:"endpoints"`
}

type fileEndpoint struct {
	Path  string            `json:"path"`
	Rules []json.RawMessage `json:"rules"`
}

func (s *Server) exportProject(r *http.Request, id int) (any, error) {
	if _, err := s.projects.Project(r.Context(), id); err != nil {
		return nil, err
	}
	endpoints, err := s.store.endpoints(r.Context(), id)
	if err != nil {
		return nil, err
	}
	out := file{fileVersion, []fileEndpoint{}}
	for _, e := range endpoints {
		rules, err := s.store.rules(r.Context(), e.ID)
		if err != nil {
			return nil, err
		}
		fe := fileEndpoint{e.Path, []json.RawMessage{}}
		for _, r := range rules {
			raw, err := json.Marshal(r.Content)
			if err != nil {
				return nil, err
			}
			fe.Rules = append(fe.Rules, raw)
		}
		out.Endpoints = append(out.Endpoints, fe)
	}
	return out, nil
}

// readRules reads and validates a whole list. nil means the default.
func readRules(raw []json.RawMessage, path string) ([]Content, error) {
	if raw == nil {
		return []Content{echo()}, nil
	}
	out := []Content{}
	for i, r := range raw {
		c, err := readContent(r, blank())
		if err != nil {
			return nil, bad(fmt.Sprintf("Rule %d: %v", i+1, err))
		}
		c.Name = strings.TrimSpace(c.Name)
		if f := checkRule(c, path); len(f) > 0 {
			return nil, bad(fmt.Sprintf("Rule %d, %s", i+1, f.first()))
		}
		out = append(out, c)
	}
	return out, nil
}

// importProject adds a file's endpoints to a project, all or none. Ones with
// the same path are replaced; the others stay.
func (s *Server) importProject(r *http.Request, id int) (any, error) {
	raw, err := readAll(r)
	if err != nil {
		return nil, err
	}
	if _, err := s.projects.Project(r.Context(), id); err != nil {
		return nil, err
	}
	n, err := s.importFile(r.Context(), raw, id)
	return map[string]int{"endpoints": n}, err
}

func (s *Server) importFile(ctx context.Context, raw []byte, projectID int) (int, error) {
	var in file
	if json.Unmarshal(raw, &in) != nil || in.Version == 0 {
		return 0, bad("This isn't an export of WebSocket mocks.")
	}
	if in.Version > fileVersion {
		return 0, bad("This file was made by a newer Mocker. Update this one to import it.")
	}
	if len(in.Endpoints) == 0 {
		return 0, bad("This file has no endpoints.")
	}
	existing, err := s.store.endpoints(ctx, projectID)
	if err != nil {
		return 0, err
	}
	var list []branch
	var seen []Endpoint
	for i, fe := range in.Endpoints {
		e := Endpoint{ID: -i - 1, Path: api.NormalizePath(fe.Path)}
		if f := checkEndpoint(e, seen); len(f) > 0 {
			return 0, bad(e.Path + ": " + f["path"])
		}
		seen = append(seen, e)
		rules, err := readRules(fe.Rules, e.Path)
		if err != nil {
			return 0, bad(e.Path + ": " + err.Error())
		}
		e.ID, e.ProjectID = 0, projectID
		for _, x := range existing {
			if api.SamePath(x.Path, e.Path) {
				e.ID = x.ID
			}
		}
		list = append(list, branch{e, rules})
	}
	if _, err := s.store.put(ctx, list...); err != nil {
		return 0, err
	}
	return len(list), nil
}
