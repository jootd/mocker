package api

import (
	"fmt"
	"net/http"
	"net/textproto"
	"regexp"
	"slices"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/router"
)

// ReservedProject is the path prefix the admin UI and API live under.
const ReservedProject = "_mocker"

const maxDelayMs = 60_000

var (
	projectName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._~-]*$`)
	headerName  = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
	paramName   = regexp.MustCompile(`^\{[A-Za-z_][A-Za-z0-9_-]*\}$`)

	methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}
)

// fields maps an input name to what is wrong with it.
type fields map[string]string

func validateProject(name string, id int, all []mocks.Project) fields {
	f := fields{}
	switch {
	case name == "":
		f["name"] = "Enter a project name."
	case len(name) > 100:
		f["name"] = "Use 100 characters or fewer."
	case !projectName.MatchString(name):
		f["name"] = "Use letters, numbers, dots, dashes and underscores. The name is part of the URL."
	case name == ReservedProject:
		f["name"] = "This name is reserved."
	}
	for _, p := range all {
		if p.ID != id && p.Name == name {
			f["name"] = "A project with this name already exists."
		}
	}
	return f
}

// shape blanks out param names: /users/{id} and /users/{uid} are the same route.
func shape(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if router.IsParam(p) {
			parts[i] = "{}"
		}
	}
	return strings.Join(parts, "/")
}

func validateEndpoint(r mocks.Endpoint, siblings []mocks.Endpoint) fields {
	f := fields{}
	if !slices.Contains(methods, r.Method) {
		f["method"] = "Choose one of " + strings.Join(methods, ", ") + "."
	}
	if strings.ContainsAny(r.Path, "?# \t\r\n") {
		f["path"] = "Leave out spaces, query strings and fragments."
	} else {
		for _, s := range strings.Split(r.Path, "/") {
			if strings.ContainsAny(s, "{}") && !paramName.MatchString(s) {
				f["path"] = "A parameter must fill a whole segment, like /users/{id}."
			}
		}
		params := router.PathParams(r.Path)
		slices.Sort(params)
		if len(slices.Compact(slices.Clone(params))) < len(params) {
			f["path"] = "Give each parameter its own name."
		}
	}
	for _, s := range siblings {
		if s.ID != r.ID && s.Method == r.Method && shape(s.Path) == shape(r.Path) {
			f["path"] = fmt.Sprintf("%s %s already exists in this project.", s.Method, s.Path)
		}
	}
	return f
}

// validateParamsInUse keeps a renamed or dropped path parameter from silently
// breaking the conditions that rely on it.
func validateParamsInUse(path string, responses []mocks.Response) fields {
	params := router.PathParams(path)
	for _, p := range responses {
		for _, c := range p.Conditions {
			if c.Source == mocks.SourcePath && !slices.Contains(params, c.Name) {
				return fields{"path": fmt.Sprintf("The response “%s” has a condition on {%s}. Keep it in the path, or change that response first.", p.Name, c.Name)}
			}
		}
		for _, name := range templateParams(p) {
			if !slices.Contains(params, name) {
				return fields{"path": fmt.Sprintf("The response “%s” uses {{path.%s}}. Keep it in the path, or change that response first.", p.Name, name)}
			}
		}
	}
	return nil
}

// templateParams lists the path parameters a response's placeholders use.
func templateParams(p mocks.Response) []string {
	if !p.Template {
		return nil
	}
	templates, err := router.ResponseTemplates(p)
	if err != nil {
		return nil
	}
	var names []string
	for _, t := range templates {
		names = append(names, t.PathParams()...)
	}
	return names
}

func validateCondition(c mocks.Condition, path string) string {
	switch c.Source {
	case mocks.SourceQuery:
		if c.Name == "" {
			return "enter a query parameter name."
		}
	case mocks.SourceHeader:
		if !headerName.MatchString(c.Name) {
			return "enter a valid header name."
		}
	case mocks.SourcePath:
		if !slices.Contains(router.PathParams(path), c.Name) {
			return fmt.Sprintf("the path has no {%s} parameter.", c.Name)
		}
	case mocks.SourceBody:
		if c.Name == "" || slices.Contains(strings.Split(c.Name, "."), "") {
			return "enter a body field, like email or items.0.sku."
		}
	default:
		return "choose query, header, path or body."
	}
	switch c.Op {
	case mocks.OpEquals, mocks.OpPresent, mocks.OpAbsent:
	case mocks.OpContains, mocks.OpRegex:
		if c.Value == "" {
			return "enter a value."
		}
		if _, err := regexp.Compile(c.Value); c.Op == mocks.OpRegex && err != nil {
			return "not a valid regular expression: " + strings.TrimPrefix(err.Error(), "error parsing regexp: ") + "."
		}
	default:
		return "choose equals, contains, regex, present or absent."
	}
	return ""
}

func validateResponse(p mocks.Response, path string) fields {
	f := fields{}
	if len(p.Name) > 100 {
		f["name"] = "Use 100 characters or fewer."
	}

	for i, c := range p.Conditions {
		if problem := validateCondition(c, path); problem != "" {
			f["conditions"] = fmt.Sprintf("Condition %d: %s", i+1, problem)
			break
		}
	}

	switch p.MatchMode {
	case mocks.MatchAny, mocks.MatchExact:
	case mocks.MatchContains:
		if _, err := router.ParseJSON([]byte(p.MatchBody)); err != nil {
			f["matchBody"] = "Not valid JSON: " + err.Error()
		}
	case mocks.MatchSchema:
		if _, err := router.CompileSchema(p.MatchBody); err != nil {
			f["matchBody"] = "Not a valid JSON Schema: " + err.Error()
		}
	default:
		f["matchMode"] = "Choose any, exact, contains or schema."
	}

	// 1xx codes are interim and cannot be a final answer.
	if p.Status < 200 || p.Status > 599 {
		f["status"] = "Use a status from 200 to 599."
	}
	if p.DelayMs < 0 || p.DelayMs > maxDelayMs {
		f["delayMs"] = "Use a delay from 0 to 60000 ms."
	}
	if strings.ContainsAny(p.ContentType, "\r\n") {
		f["contentType"] = "Must be a single line."
	}
	body := p.Body
	if p.Template {
		if templates, err := router.ResponseTemplates(p); err != nil {
			f["body"] = "Placeholders: " + err.Error() + "."
		} else {
			body = templates[0].Sample()
			for _, name := range templateParams(p) {
				if !slices.Contains(router.PathParams(path), name) {
					f["body"] = fmt.Sprintf("{{path.%s}} is used, but the path has no {%s} parameter.", name, name)
				}
			}
		}
	}
	if router.IsJSON(p.ContentType) && strings.TrimSpace(body) != "" && f["body"] == "" {
		if _, err := router.ParseJSON([]byte(body)); err != nil {
			f["body"] = "Not valid JSON: " + err.Error()
		}
	}
	for _, h := range p.Headers {
		switch name := textproto.CanonicalMIMEHeaderKey(h.Name); {
		case !headerName.MatchString(h.Name):
			f["headers"] = fmt.Sprintf("%q is not a valid header name.", h.Name)
		case strings.ContainsAny(h.Value, "\r\n\x00"):
			f["headers"] = fmt.Sprintf("The value of %s must be a single line.", name)
		case name == "Content-Type":
			f["headers"] = "Set Content-Type with the content type field."
		case name == "Content-Length" || name == "Transfer-Encoding":
			f["headers"] = name + " is set automatically."
		}
	}
	return f
}

// jsonOnly rejects writes a plain cross-site form could send. YAML is for
// importing OpenAPI files; browsers treat it as strictly as JSON.
func jsonOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost || r.Method == http.MethodPut {
			ct, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
			if ct = strings.ToLower(strings.TrimSpace(ct)); ct != "application/json" && ct != "application/yaml" {
				writeError(w, http.StatusUnsupportedMediaType, "Send Content-Type: application/json.", nil)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
