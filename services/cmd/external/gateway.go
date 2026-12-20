package main

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

type gatewayRequestKey struct{}

func (a *application) gatewayHandler(mux *http.ServeMux) http.Handler {
	next := a.accountAccessMiddleware(mux)
	traced := a.tel.HTTP("", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		original := r.Context().Value(gatewayRequestKey{}).(*http.Request)
		next.ServeHTTP(w, original.WithContext(r.Context()))
	}))

	return cors(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api" && !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		_, pattern := mux.Handler(r)
		if pattern == "" {
			switch {
			case r.URL.Path == "/api/me" && a.accountProfilesEnabled() &&
				(r.Method == http.MethodGet || r.Method == http.MethodHead):
				pattern = "GET /api/me"
			default:
				pattern = "HTTP /api/{unmatched}"
			}
		}
		_, route, _ := strings.Cut(pattern, " ")
		// Instrument the route template before authentication or account lookup.
		// Pass the original URL and body to routing and access checks.
		observed := r.WithContext(context.WithValue(r.Context(), gatewayRequestKey{}, r))
		observed.Pattern = pattern
		observed.URL = &url.URL{Path: route}
		observed.RequestURI = route
		traced.ServeHTTP(w, observed)
	}))
}
