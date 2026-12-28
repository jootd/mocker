package router

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/jootd/mocker/mocks"
)

type segment struct {
	text  string
	param bool
}

type rule struct {
	conditions []condition
	match      matcher
	templates  []*Template // nil when the response is sent as written
	response   mocks.Response
}

type tableProject struct {
	id     int
	prefix []string
	cors   bool
}

type route struct {
	id       int
	project  *tableProject
	method   string
	segments []segment
	rules    []rule
}

// table is immutable once built, so requests read it without locking.
type table struct {
	projects []*tableProject
	routes   []route
}

// IsParam reports whether a path segment is a placeholder such as {id}.
func IsParam(s string) bool {
	return len(s) > 2 && s[0] == '{' && s[len(s)-1] == '}'
}

func splitPath(p string) []string { return strings.Split(strings.TrimPrefix(p, "/"), "/") }

// buildTable returns the table and any rules it had to leave out.
func buildTable(projects []mocks.Project, endpoints []mocks.Endpoint, responses []mocks.Response) (*table, []error) {
	var skipped []error
	t := &table{}

	byID := make(map[int]*tableProject, len(projects))
	for _, p := range projects {
		tp := &tableProject{id: p.ID, prefix: splitPath(p.Name), cors: p.CORS}
		byID[p.ID] = tp
		t.projects = append(t.projects, tp)
	}

	rules := map[int][]rule{}
	for _, p := range responses {
		m, err := newMatcher(p.MatchMode, p.MatchBody)
		var conditions []condition
		if err == nil {
			conditions, err = newConditions(p.Conditions)
		}
		var templates []*Template
		if err == nil && p.Template {
			templates, err = ResponseTemplates(p)
		}
		if err != nil {
			skipped = append(skipped, fmt.Errorf("response %d (%q) skipped: %w", p.ID, p.Name, err))
			continue
		}
		rules[p.EndpointID] = append(rules[p.EndpointID], rule{conditions: conditions, match: m, templates: templates, response: p})
	}

	for _, r := range endpoints {
		proj, ok := byID[r.ProjectID]
		if !ok {
			continue
		}
		rt := route{id: r.ID, project: proj, method: r.Method, rules: rules[r.ID]}
		for _, s := range proj.prefix {
			rt.segments = append(rt.segments, segment{text: s})
		}
		for _, s := range splitPath(r.Path) {
			rt.segments = append(rt.segments, segment{text: s, param: IsParam(s)})
		}
		t.routes = append(t.routes, rt)
	}
	return t, skipped
}

func (r *route) matches(path []string) bool {
	if len(path) != len(r.segments) {
		return false
	}
	for i, s := range r.segments {
		if s.param {
			if path[i] == "" {
				return false
			}
		} else if s.text != path[i] {
			return false
		}
	}
	return true
}

// moreSpecific prefers a literal over a param at the first segment where the
// two differ. Identical shapes (possible in older databases) go to the newest.
func (r *route) moreSpecific(o *route) bool {
	for i := range r.segments {
		if r.segments[i].param != o.segments[i].param {
			return !r.segments[i].param
		}
	}
	return r.id > o.id
}

// find returns the best route, or the methods the path does support.
func (t *table) find(method, urlPath string) (*route, []string) {
	path := splitPath(urlPath)
	var allowed []string
	best := func(method string) *route {
		var b *route
		for i := range t.routes {
			r := &t.routes[i]
			if !r.matches(path) {
				continue
			}
			if !slices.Contains(allowed, r.method) {
				allowed = append(allowed, r.method)
			}
			if r.method == method && (b == nil || r.moreSpecific(b)) {
				b = r
			}
		}
		return b
	}
	r := best(method)
	if r == nil && method == http.MethodHead {
		r = best(http.MethodGet)
	}
	return r, allowed
}

// findProject returns the project a path belongs to, or nil.
func (t *table) findProject(urlPath string) *tableProject {
	path := splitPath(urlPath)
	var best *tableProject
	for _, p := range t.projects {
		if len(path) >= len(p.prefix) && slices.Equal(path[:len(p.prefix)], p.prefix) &&
			(best == nil || len(p.prefix) > len(best.prefix)) {
			best = p
		}
	}
	return best
}

// mockPath is the path within the project, the way endpoints store it.
func (p *tableProject) mockPath(urlPath string) string {
	return "/" + strings.Join(splitPath(urlPath)[len(p.prefix):], "/")
}
