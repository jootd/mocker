package api

// This file lets package socket validate like the HTTP mocks do. Nothing else
// depends on it.

import "github.com/jootd/mocker/mocks"

// NormalizePath trims a path and makes it start with one slash.
func NormalizePath(path string) string { return normalizeEndpoint(mocks.Endpoint{Path: path}).Path }

// CheckPath returns what is wrong with an endpoint path, or "".
func CheckPath(path string) string {
	return validateEndpoint(mocks.Endpoint{Method: methods[0], Path: path}, nil)["path"]
}

// SamePath ignores parameter names: /users/{id} and /users/{uid} are the same.
func SamePath(a, b string) bool { return shape(a) == shape(b) }

// CheckRule validates conditions and a body rule. It returns problems by field.
func CheckRule(conditions []mocks.Condition, mode mocks.MatchMode, body, path string) map[string]string {
	return validateResponse(mocks.Response{Conditions: conditions, MatchMode: mode, MatchBody: body, Status: 200}, path)
}
