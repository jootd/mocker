package router

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jootd/mocker/mocks"
	"github.com/xeipuuv/gojsonschema"
)

// explain says why a rule that did not match body failed.
func explain(p mocks.Response, body []byte) string {
	if strings.TrimSpace(string(body)) == "" {
		return "The request has no body."
	}
	want, wantErr := ParseJSON([]byte(p.MatchBody))
	if p.MatchMode == mocks.MatchExact && wantErr != nil {
		return "The text differs."
	}
	got, err := ParseJSON(body)
	if err != nil {
		return "The request body is not valid JSON."
	}
	if p.MatchMode == mocks.MatchSchema {
		schema, err := CompileSchema(p.MatchBody)
		if err != nil {
			return "The saved schema is not valid."
		}
		result, err := schema.Validate(gojsonschema.NewBytesLoader(body))
		if err != nil || len(result.Errors()) == 0 {
			return "The body does not validate."
		}
		return result.Errors()[0].String()
	}
	return difference(want, got, "", p.MatchMode == mocks.MatchContains)
}

// difference describes the first place got departs from want.
func difference(want, got any, at string, subset bool) string {
	where := at
	if where == "" {
		where = "The body"
	}
	switch x := want.(type) {
	case map[string]any:
		y, ok := got.(map[string]any)
		if !ok {
			break
		}
		for _, k := range slices.Sorted(maps.Keys(x)) {
			child := strings.TrimPrefix(at+"."+k, ".")
			v, ok := y[k]
			if !ok {
				return child + " is missing."
			}
			if d := difference(x[k], v, child, subset); d != "" {
				return d
			}
		}
		if !subset {
			for _, k := range slices.Sorted(maps.Keys(y)) {
				if _, ok := x[k]; !ok {
					return strings.TrimPrefix(at+"."+k, ".") + " is not in the saved body."
				}
			}
		}
		return ""
	case []any:
		y, ok := got.([]any)
		if !ok {
			break
		}
		if subset {
			for _, v := range x {
				if !slices.ContainsFunc(y, func(w any) bool { return jsonContains(v, w) }) {
					return fmt.Sprintf("%s has no item matching %s.", where, short(v))
				}
			}
			return ""
		}
		if len(x) != len(y) {
			return fmt.Sprintf("%s has %d items, expected %d.", where, len(y), len(x))
		}
		for i := range x {
			if d := difference(x[i], y[i], fmt.Sprintf("%s[%d]", at, i), subset); d != "" {
				return d
			}
		}
		return ""
	}
	if jsonEqual(want, got) {
		return ""
	}
	return fmt.Sprintf("%s is %s, expected %s.", where, short(got), short(want))
}

func short(v any) string {
	b, _ := json.Marshal(v)
	if r := []rune(string(b)); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return string(b)
}
