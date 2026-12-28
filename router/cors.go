package router

import (
	"net/http"
	"strings"

	"github.com/jootd/mocker/mocks"
)

func isPreflight(r *http.Request) bool {
	return r.Method == http.MethodOptions && r.Header.Get("Origin") != "" && r.Header.Get("Access-Control-Request-Method") != ""
}

// allowOrigin lets the calling page read the answer. The origin is echoed
// because browsers refuse "*" for requests that carry cookies.
func allowOrigin(w http.ResponseWriter, r *http.Request) {
	w.Header().Add("Vary", "Origin")
	if origin := r.Header.Get("Origin"); origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		w.Header().Set("Access-Control-Expose-Headers", errorHeader)
	}
}

func answerPreflight(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Methods", r.Header.Get("Access-Control-Request-Method"))
	if h := r.Header.Get("Access-Control-Request-Headers"); h != "" {
		w.Header().Set("Access-Control-Allow-Headers", h)
	}
	w.WriteHeader(http.StatusNoContent)
}

// setHeaders adds the mock's headers. CORS headers written by hand replace the
// automatic ones; sending both would make browsers reject the response.
func setHeaders(w http.ResponseWriter, headers []mocks.Header) {
	var names []string
	for _, h := range headers {
		if strings.HasPrefix(http.CanonicalHeaderKey(h.Name), "Access-Control-") {
			w.Header().Del(h.Name)
		} else {
			names = append(names, h.Name)
		}
	}
	if w.Header().Get("Access-Control-Expose-Headers") != "" && len(names) > 0 {
		w.Header().Set("Access-Control-Expose-Headers", strings.Join(names, ", "))
	}
	for _, h := range headers {
		w.Header().Add(h.Name, h.Value)
	}
}
