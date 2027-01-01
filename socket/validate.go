package socket

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/jootd/mocker/router"
	"github.com/jootd/mocker/web/api"
)

const (
	maxDelayMs  = 60_000
	minRepeatMs = 100
	maxMessages = 2000
	maxReason   = 123 // bytes, from the WebSocket standard
)

// fields maps an input name to what is wrong with it.
type fields map[string]string

func (f fields) first() string {
	for _, k := range slices.Sorted(maps.Keys(f)) {
		return k + ": " + f[k]
	}
	return ""
}

func checkEndpoint(e Endpoint, siblings []Endpoint) fields {
	if problem := api.CheckPath(e.Path); problem != "" {
		return fields{"path": problem}
	}
	for _, s := range siblings {
		if s.ID != e.ID && api.SamePath(s.Path, e.Path) {
			return fields{"path": fmt.Sprintf("WS %s already exists in this project.", s.Path)}
		}
	}
	return nil
}

// checkBody returns what is wrong with something that will be sent, or "".
func checkBody(body string, format Format, template bool, path string) string {
	if template {
		t, err := router.ParseTemplate(body, format.contentType())
		if err != nil {
			return "Placeholders: " + err.Error() + "."
		}
		for _, name := range t.PathParams() {
			if !slices.Contains(router.PathParams(path), name) {
				return fmt.Sprintf("{{path.%s}} is used, but the path has no {%s} parameter.", name, name)
			}
		}
		body = t.Sample()
	}
	if format == JSON {
		if strings.TrimSpace(body) == "" {
			return "Write a message first. It is empty."
		}
		if _, err := router.ParseJSON([]byte(body)); err != nil {
			return "Not valid JSON: " + err.Error()
		}
	}
	return ""
}

// canClose reports whether a code may be sent. The others are reserved.
func canClose(code int) bool {
	return code >= 1000 && code <= 1003 || code >= 1007 && code <= 1014 || code >= 3000 && code <= 4999
}

func checkRule(c Content, path string) fields {
	f := fields(api.CheckRule(c.Conditions, c.MatchMode, c.MatchBody, path))
	if len(c.Name) > 100 {
		f["name"] = "Use 100 characters or fewer."
	}
	if c.Format != JSON && c.Format != Text {
		f["format"] = "Choose json or text."
		return f
	}
	if c.On == OnRefuse || c.On == OnConnect {
		if slices.ContainsFunc(c.Conditions, func(c mocks.Condition) bool { return c.Source == mocks.SourceBody }) {
			f["conditions"] = "There is no message yet when an app connects. Use a query, header or path condition."
		}
		if c.MatchMode != mocks.MatchAny {
			f["matchMode"] = "There is no message yet when an app connects. Use any."
		}
	}

	switch c.On {
	case OnRefuse:
		if c.Status < 400 || c.Status > 599 {
			f["status"] = "Use a status from 400 to 599."
		}
		if c.Body != "" {
			if problem := checkBody(c.Body, c.Format, c.Template, path); problem != "" {
				f["body"] = problem
			}
		}
		if len(c.Messages) > 0 || c.RepeatMs != 0 || c.CloseCode != 0 || c.CloseReason != "" {
			f["messages"] = "A refused connection gets no messages. Use status and body."
		}
		return f
	case OnConnect, OnMessage:
	default:
		f["on"] = "Choose message, connect or refuse."
		return f
	}

	if c.Body != "" {
		f["body"] = "Only for refusing a connection. Use messages."
	}
	switch {
	case len(c.Messages) == 0 && c.CloseCode == 0:
		f["messages"] = "Add a message, or close the connection."
	case len(c.Messages) > maxMessages:
		f["messages"] = fmt.Sprintf("Use %d messages or fewer.", maxMessages)
	}
	for i, m := range c.Messages {
		problem := checkBody(m.Body, c.Format, c.Template, path)
		if m.DelayMs < 0 || m.DelayMs > maxDelayMs {
			problem = fmt.Sprintf("Use a delay from 0 to %d ms.", maxDelayMs)
		}
		if problem != "" {
			f["messages"] = fmt.Sprintf("Message %d: %s", i+1, problem)
			break
		}
	}
	switch {
	case c.RepeatMs == 0:
	case c.RepeatMs < minRepeatMs || c.RepeatMs > maxDelayMs:
		f["repeatMs"] = fmt.Sprintf("Use %d to %d ms, or 0 to send once.", minRepeatMs, maxDelayMs)
	case c.CloseCode != 0:
		f["repeatMs"] = "Either repeat or close, not both."
	case len(c.Messages) == 0:
		f["repeatMs"] = "There is no message to repeat."
	}
	switch {
	case c.CloseCode == 0 && c.CloseReason != "":
		f["closeReason"] = "A reason needs a close code."
	case c.CloseCode != 0 && !canClose(c.CloseCode):
		f["closeCode"] = "Use 1000 to 1003, 1007 to 1014, or 3000 to 4999."
	case len(c.CloseReason) > maxReason:
		f["closeReason"] = fmt.Sprintf("Use %d bytes or fewer.", maxReason)
	}
	return f
}

// checkParamsInUse keeps a renamed path parameter from silently breaking the
// rules that rely on it.
func checkParamsInUse(path string, rules []Rule) fields {
	params := router.PathParams(path)
	for _, r := range rules {
		var used []string
		for _, c := range r.Conditions {
			if c.Source == mocks.SourcePath {
				used = append(used, c.Name)
			}
		}
		if r.Template {
			texts := []string{r.Body}
			for _, m := range r.Messages {
				texts = append(texts, m.Body)
			}
			for _, text := range texts {
				if t, err := router.ParseTemplate(text, r.Format.contentType()); err == nil {
					used = append(used, t.PathParams()...)
				}
			}
		}
		for _, name := range used {
			if !slices.Contains(params, name) {
				return fields{"path": fmt.Sprintf("The rule “%s” uses {%s}. Keep it in the path, or change that rule first.", strings.TrimSpace(r.Name), name)}
			}
		}
	}
	return nil
}
