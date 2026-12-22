package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccountAccess(t *testing.T) {
	t.Setenv("COINLEAF_COGNITO_ISSUER", "https://issuer.example")
	t.Setenv("COINLEAF_ADMIN_EMAIL", "admin@example.org")
	const personal = "00000000-0000-0000-0000-000000000099"
	app := &application{usersURL: "http://users"}
	app.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch r.URL.Path {
		case "/v1/account/resolve":
			var identity map[string]string
			if json.NewDecoder(r.Body).Decode(&identity) != nil || identity["issuer"] != "https://issuer.example" || identity["subject"] != "subject" {
				t.Fatal("invalid identity passed to users")
			}
			_ = json.NewEncoder(w).Encode(accountProfile{ID: personal, Email: identity["email"]})
		case "/v1/users/" + alexTestProfile:
			_ = json.NewEncoder(w).Encode(accountProfile{ID: alexTestProfile})
		case "/v1/users/" + blairTestProfile:
			_ = json.NewEncoder(w).Encode(accountProfile{ID: blairTestProfile})
		default:
			t.Fatalf("unexpected upstream path %s", r.URL.Path)
		}
		return w.Result(), nil
	})}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(demoActorHeader) == "" {
			t.Fatal("missing resolved actor")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	handler := app.accountAccessMiddleware(next)
	for _, test := range []struct {
		name, email, actor, path, body string
		status                         int
	}{
		{"missing identity", "", "", "/api/me", "", 401},
		{"personal default", "person@example.org", "", "/api/transactions", "", 204},
		{"personal cannot select test", "person@example.org", alexTestProfile, "/api/transactions", "", 403},
		{"admin can select test", "ADMIN@example.org", alexTestProfile, "/api/transactions", "", 204},
		{"admin cannot select another person", "admin@example.org", "00000000-0000-0000-0000-000000000088", "/api/transactions", "", 403},
		{"forged query", "person@example.org", "", "/api/transactions?user_id=" + alexTestProfile, "", 403},
		{"forged body", "person@example.org", "", "/api/transactions", `{"USER_ID":"` + alexTestProfile + `"}`, 403},
		{"me ignores selector", "person@example.org", alexTestProfile, "/api/me", "", 200},
	} {
		t.Run(test.name, func(t *testing.T) {
			method := http.MethodGet
			if test.body != "" {
				method = http.MethodPost
			}
			r := httptest.NewRequest(method, test.path, strings.NewReader(test.body))
			if test.email != "" {
				r.Header.Set("X-Auth-Request-User", "subject")
				r.Header.Set("X-Auth-Request-Email", test.email)
			}
			if test.actor != "" {
				r.Header.Set(demoActorHeader, test.actor)
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != test.status {
				t.Fatalf("got %d, want %d", w.Code, test.status)
			}
			if test.path == "/api/me" && test.status == 200 && !strings.Contains(w.Body.String(), `"test_profiles":[]`) {
				t.Fatalf("test profiles exposed: %s", w.Body)
			}
		})
	}
}

func TestAccountDirectoryIsolation(t *testing.T) {
	access := accountAccess{
		Profile: accountProfile{ID: "personal", Email: "personal@example.org"},
		TestProfiles: []accountProfile{
			{ID: alexTestProfile, Email: "alex@example.test"},
			{ID: blairTestProfile, Email: "blair@example.test"},
		},
		actor: "personal",
	}
	app := &application{}
	request := httptest.NewRequest(http.MethodGet, "/api/shared-spaces", nil)
	request = request.WithContext(context.WithValue(request.Context(), accountAccessKey{}, access))
	users, err := app.demoUsers(request)
	if err != nil || len(users) != 1 || users[0].ID != "personal" {
		t.Fatalf("personal directory contains test profiles: %v, %v", users, err)
	}
	access.actor = alexTestProfile
	request = request.WithContext(context.WithValue(request.Context(), accountAccessKey{}, access))
	users, err = app.demoUsers(request)
	if err != nil || len(users) != 2 || users[0].ID != alexTestProfile || users[1].ID != blairTestProfile {
		t.Fatalf("test directory contains personal profile: %v, %v", users, err)
	}
}
