package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReadyLocal(t *testing.T) {
	response := httptest.NewRecorder()
	readyLocal(response, httptest.NewRequest(http.MethodGet, "/ready-local", nil))
	if response.Code != http.StatusOK || response.Body.String() != "{\"status\":\"ready\"}\n" {
		t.Fatalf("unexpected readiness response %d %s", response.Code, response.Body.String())
	}
}
