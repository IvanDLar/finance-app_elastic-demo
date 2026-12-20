package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/google/uuid"
)

const (
	alexTestProfile  = "00000000-0000-0000-0000-000000000001"
	blairTestProfile = "00000000-0000-0000-0000-000000000002"
)

type accountProfile struct {
	ID          string    `json:"id"`
	Email       string    `json:"email"`
	DisplayName string    `json:"display_name"`
	Tier        string    `json:"tier"`
	CreatedAt   time.Time `json:"created_at"`
}

type accountAccess struct {
	Profile      accountProfile   `json:"profile"`
	TestProfiles []accountProfile `json:"test_profiles"`
	actor        string
}

type accountAccessKey struct{}

func requestAccount(r *http.Request) (accountAccess, bool) {
	access, ok := r.Context().Value(accountAccessKey{}).(accountAccess)
	return access, ok
}

func (a *application) accountProfilesEnabled() bool {
	return strings.TrimSpace(envOr("COINLEAF_COGNITO_ISSUER", "")) != ""
}

// accountAccessMiddleware trusts only identity headers injected by the authenticated edge.
// The edge strips caller headers and the gateway is private in the EC2 deployment.
func (a *application) accountAccessMiddleware(next http.Handler) http.Handler {
	if !a.accountProfilesEnabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/api" {
			next.ServeHTTP(w, r)
			return
		}
		subject := r.Header.Get("X-Auth-Request-User")
		email := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Auth-Request-Email")))
		if subject == "" || email == "" || len(r.Header.Values("X-Auth-Request-User")) != 1 || len(r.Header.Values("X-Auth-Request-Email")) != 1 {
			httpx.Error(w, http.StatusUnauthorized, "sign in required")
			return
		}
		identity, _ := json.Marshal(map[string]string{"issuer": envOr("COINLEAF_COGNITO_ISSUER", ""), "subject": subject, "email": email})
		status, payload, err := a.call(r.Context(), http.MethodPost, a.usersURL+"/v1/account/resolve", identity)
		var profile accountProfile
		if err != nil || status != http.StatusOK || json.Unmarshal(payload, &profile) != nil || profile.ID == "" {
			httpx.Error(w, http.StatusServiceUnavailable, "could not resolve account")
			return
		}
		access := accountAccess{Profile: profile, TestProfiles: []accountProfile{}, actor: profile.ID}
		admin := strings.ToLower(strings.TrimSpace(envOr("COINLEAF_ADMIN_EMAIL", "")))
		if admin != "" && email == admin {
			for _, id := range []string{alexTestProfile, blairTestProfile} {
				status, data, err := a.call(r.Context(), http.MethodGet, a.usersURL+"/v1/users/"+id, nil)
				var test accountProfile
				if err != nil || status != http.StatusOK || json.Unmarshal(data, &test) != nil || test.ID != id {
					httpx.Error(w, http.StatusServiceUnavailable, "could not load test profiles")
					return
				}
				access.TestProfiles = append(access.TestProfiles, test)
			}
		}
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/api/me" {
			w.Header().Set("Cache-Control", "no-store")
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			httpx.JSON(w, http.StatusOK, access)
			return
		}
		values := r.Header.Values(demoActorHeader)
		if len(values) > 1 {
			httpx.Error(w, http.StatusForbidden, "profile access denied")
			return
		}
		if len(values) == 1 && values[0] != "" {
			id, err := uuid.Parse(values[0])
			if err != nil || !access.permits(id.String()) {
				httpx.Error(w, http.StatusForbidden, "profile access denied")
				return
			}
			access.actor = id.String()
		}
		for _, id := range r.URL.Query()["user_id"] {
			parsed, err := uuid.Parse(id)
			if err != nil || parsed.String() != access.actor {
				httpx.Error(w, http.StatusForbidden, "profile access denied")
				return
			}
		}
		if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, "invalid request body")
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			if len(body) > 0 {
				var fields map[string]json.RawMessage
				if json.Unmarshal(body, &fields) == nil {
					for key, raw := range fields {
						if !strings.EqualFold(key, "user_id") {
							continue
						}
						var id string
						if json.Unmarshal(raw, &id) != nil {
							httpx.Error(w, http.StatusForbidden, "profile access denied")
							return
						}
						parsed, err := uuid.Parse(id)
						demoCheckout := a.demoRemote && r.Method == http.MethodPost &&
							r.URL.Path == "/api/store/checkout" && parsed.String() == paymentdemo.UserID
						if err != nil || (!demoCheckout && parsed.String() != access.actor) {
							httpx.Error(w, http.StatusForbidden, "profile access denied")
							return
						}
					}
				}
			}
		}
		// Supply the current profile for legacy endpoints that require a user_id.
		if r.Method == http.MethodGet && (r.URL.Path == "/api/transactions" ||
			r.URL.Path == "/api/store/orders" || r.URL.Path == "/api/store/premium" ||
			r.URL.Path == "/api/store/checkout/status") && !r.URL.Query().Has("user_id") {
			query := r.URL.Query()
			query.Set("user_id", access.actor)
			r.URL.RawQuery = query.Encode()
		}
		if r.Method == http.MethodPost && (r.URL.Path == "/api/transactions" ||
			r.URL.Path == "/api/store/checkout" || r.URL.Path == "/api/store/premium/cancel") ||
			r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/transactions/") {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				httpx.Error(w, http.StatusBadRequest, "invalid request body")
				return
			}
			var fields map[string]json.RawMessage
			if json.Unmarshal(body, &fields) == nil && fields != nil {
				hasActor := false
				for key := range fields {
					hasActor = hasActor || strings.EqualFold(key, "user_id")
				}
				if !hasActor {
					fields["user_id"], _ = json.Marshal(access.actor)
					body, _ = json.Marshal(fields)
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
		}
		ctx := context.WithValue(r.Context(), accountAccessKey{}, access)
		r = r.Clone(ctx)
		r.Header.Set(demoActorHeader, access.actor)
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/api/users" {
			w.Header().Set("Cache-Control", "no-store")
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			httpx.JSON(w, http.StatusOK, []accountProfile{access.Profile})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (access accountAccess) permits(id string) bool {
	if id == access.Profile.ID {
		return true
	}
	for _, profile := range access.TestProfiles {
		if id == profile.ID {
			return true
		}
	}
	return false
}
