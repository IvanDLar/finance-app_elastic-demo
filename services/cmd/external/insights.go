package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/google/uuid"
)

func (a *application) registerInsightsRoutes(mux *http.ServeMux) {
	for _, route := range []struct{ pattern, operation, destination string }{
		{"GET /api/me/preferences", "gateway.preferences.read", a.usersURL + "/v1/me/preferences"},
		{"PATCH /api/me/preferences", "gateway.preferences.update", a.usersURL + "/v1/me/preferences"},
		{"POST /api/transactions/query", "gateway.transactions.query", a.moneyURL + "/v1/transactions/query"},
	} {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a.forwardInsights(w, r, route.operation, route.destination)
		})
		mux.Handle(route.pattern, a.tel.HTTPWithoutQuery(route.pattern, handler))
	}
}

func (a *application) forwardInsights(w http.ResponseWriter, r *http.Request, operation, destination string) {
	ctx, span := a.tel.StartSpan(r.Context(), operation)
	defer span.End()
	fail := func(status int, reason, message string) {
		a.tel.OperationError(ctx, operation, reason)
		httpx.Error(w, status, message)
	}
	actor, err := uuid.Parse(r.Header.Get(demoActorHeader))
	if err != nil || len(r.Header.Values(demoActorHeader)) != 1 {
		fail(400, "invalid_actor", "select a demo user")
		return
	}
	// Preferences use the Users table directly. Validate Money's actor through
	// a static Users endpoint so the account ID stays out of instrumented URLs.
	if operation == "gateway.transactions.query" {
		check, err := http.NewRequestWithContext(ctx, http.MethodGet, a.usersURL+"/v1/me/preferences", nil)
		if err != nil {
			fail(502, "users_configuration", "users service unavailable")
			return
		}
		check.Header.Set(demoActorHeader, actor.String())
		response, err := a.client.Do(check)
		if err != nil {
			fail(502, "users_unavailable", "users service unavailable")
			return
		}
		_, readErr := io.Copy(io.Discard, response.Body)
		response.Body.Close()
		if response.StatusCode == 404 {
			fail(404, "unknown_actor", "user not found")
			return
		}
		if readErr != nil || response.StatusCode != 200 {
			fail(502, "users_unavailable", "users service unavailable")
			return
		}
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		fail(400, "request_too_large", "invalid request body")
		return
	}
	upstream, err := http.NewRequestWithContext(ctx, r.Method, destination, bytes.NewReader(body))
	if err != nil {
		fail(502, "upstream_configuration", "service unavailable")
		return
	}
	upstream.Header.Set(demoActorHeader, actor.String())
	upstream.Header.Set("Content-Type", "application/json")
	response, err := a.client.Do(upstream)
	if err != nil {
		fail(502, "upstream_unavailable", "service unavailable")
		return
	}
	defer response.Body.Close()
	// A page can contain large descriptions. Check the entire JSON response
	// before sending a success status rather than truncating it mid-record.
	const maxResponse = 64 << 20
	payload, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil || len(payload) > maxResponse || !json.Valid(payload) {
		fail(502, "invalid_upstream_response", "invalid service response")
		return
	}
	a.tel.SetHTTPStatus(span, response.StatusCode)
	if response.StatusCode >= 500 {
		fail(502, "upstream_failure", "could not load financial data")
		return
	}
	if response.StatusCode >= 400 {
		a.tel.OperationError(ctx, operation, "request_rejected")
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(response.StatusCode)
	if _, err = w.Write(payload); err != nil {
		a.tel.OperationError(ctx, operation, "response_write")
	}
}
