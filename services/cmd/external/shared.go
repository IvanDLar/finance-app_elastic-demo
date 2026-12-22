package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/google/uuid"
)

const demoActorHeader = "X-Demo-User-ID"

type directoryUser struct {
	ID    string `json:"id"`
	Email string `json:"email"`
}

// The demo directory is already exposed to the picker. Keep emails out of URLs and Money.
func (a *application) demoUsers(r *http.Request) ([]directoryUser, error) {
	if access, ok := requestAccount(r); ok {
		if access.actor == access.Profile.ID {
			return []directoryUser{{ID: access.Profile.ID, Email: access.Profile.Email}}, nil
		}
		users := make([]directoryUser, 0, len(access.TestProfiles))
		for _, profile := range access.TestProfiles {
			users = append(users, directoryUser{ID: profile.ID, Email: profile.Email})
		}
		return users, nil
	}
	status, payload, err := a.call(r.Context(), http.MethodGet, a.usersURL+"/v1/users", nil)
	var users []directoryUser
	if err != nil || status != http.StatusOK || json.Unmarshal(payload, &users) != nil {
		return nil, errors.New("users service unavailable")
	}
	return users, nil
}

func (a *application) registerSharedRoutes(mux *http.ServeMux) {
	for _, pattern := range []string{
		"GET /api/shared-spaces",
		"POST /api/shared-spaces",
		"GET /api/shared-spaces/{spaceID}",
		"POST /api/shared-spaces/{spaceID}/invitations",
		"GET /api/shared-spaces/{spaceID}/transactions",
		"POST /api/shared-spaces/{spaceID}/transactions",
		"GET /api/shared-spaces/{spaceID}/transactions/{transactionID}",
		"PATCH /api/shared-spaces/{spaceID}/transactions/{transactionID}",
		"DELETE /api/shared-spaces/{spaceID}/transactions/{transactionID}",
		"GET /api/shared-spaces/{spaceID}/transactions/{transactionID}/comments",
		"POST /api/shared-spaces/{spaceID}/transactions/{transactionID}/comments",
		"POST /api/invitations/{invitationID}/accept",
		"POST /api/invitations/{invitationID}/decline",
		"POST /api/invitations/{invitationID}/cancel",
		"GET /api/notifications",
		"POST /api/notifications/{notificationID}/read",
	} {
		mux.Handle(pattern, a.tel.HTTPWithoutQuery(pattern, http.HandlerFunc(a.sharedRequest)))
	}
}

func (a *application) sharedRequest(w http.ResponseWriter, r *http.Request) {
	actor, err := uuid.Parse(r.Header.Get(demoActorHeader))
	if err != nil || len(r.Header.Values(demoActorHeader)) != 1 {
		httpx.Error(w, http.StatusBadRequest, "select a demo user")
		return
	}
	for _, key := range []string{"spaceID", "invitationID", "notificationID", "transactionID"} {
		if id := r.PathValue(key); id != "" && uuid.Validate(id) != nil {
			httpx.Error(w, http.StatusBadRequest, "invalid resource ID")
			return
		}
	}
	users, err := a.demoUsers(r)
	if err != nil {
		httpx.Error(w, http.StatusBadGateway, "users service unavailable")
		return
	}
	if !slices.ContainsFunc(users, func(user directoryUser) bool { return user.ID == actor.String() }) {
		httpx.Error(w, http.StatusBadRequest, "unknown demo user")
		return
	}

	var body []byte
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if r.Pattern == "POST /api/shared-spaces/{spaceID}/invitations" {
		if access, authenticated := requestAccount(r); authenticated && access.actor == access.Profile.ID {
			// Resolve a single registered address for an invitation without exposing the directory.
			raw, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				httpx.Error(w, http.StatusBadRequest, "invalid request body")
				return
			}
			var input struct {
				Email string `json:"email"`
			}
			if json.Unmarshal(raw, &input) == nil {
				if user, found := a.lookupAccount(r, input.Email); found && !slices.ContainsFunc(users, func(existing directoryUser) bool { return existing.ID == user.ID }) {
					users = append(users, user)
				}
			}
			r.Body = io.NopCloser(bytes.NewReader(raw))
		}
		body, err = resolveInvitation(r, users, actor.String())
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, err.Error())
			return
		}
	} else {
		body, err = io.ReadAll(r.Body)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}
	// Only explicitly registered paths are forwarded. Never proxy caller-supplied query or headers.
	path := "/v1" + strings.TrimPrefix(r.URL.EscapedPath(), "/api")
	req, err := http.NewRequestWithContext(r.Context(), r.Method, a.moneyURL+path, bytes.NewReader(body))
	if err != nil {
		httpx.Error(w, http.StatusBadGateway, "money service unavailable")
		return
	}
	req.Header.Set(demoActorHeader, actor.String())
	if len(body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		httpx.Error(w, http.StatusBadGateway, "money service unavailable")
		return
	}
	defer resp.Body.Close()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func resolveInvitation(request *http.Request, users []directoryUser, actor string) ([]byte, error) {
	var input struct {
		Email     string `json:"email"`
		RequestID string `json:"request_id"`
	}
	if httpx.Decode(request, &input) != nil || strings.TrimSpace(input.Email) == "" {
		return nil, errors.New("enter an existing account email")
	}
	var invitee string
	for _, user := range users {
		if strings.EqualFold(strings.TrimSpace(user.Email), strings.TrimSpace(input.Email)) {
			if invitee != "" {
				return nil, errors.New("multiple accounts match this email")
			}
			invitee = user.ID
		}
	}
	if invitee == "" {
		return nil, errors.New("no account found with this email")
	}
	if invitee == actor {
		return nil, errors.New("choose a different account")
	}
	return json.Marshal(map[string]string{"invitee_id": invitee, "request_id": input.RequestID})
}

// lookupAccount resolves a registered personal account for an explicit invitation.
func (a *application) lookupAccount(r *http.Request, email string) (directoryUser, bool) {
	if strings.TrimSpace(email) == "" {
		return directoryUser{}, false
	}
	body, _ := json.Marshal(map[string]string{"email": strings.TrimSpace(email)})
	status, payload, err := a.call(r.Context(), http.MethodPost, a.usersURL+"/v1/account/lookup", body)
	var user directoryUser
	if err != nil || status != http.StatusOK || json.Unmarshal(payload, &user) != nil || user.ID == "" {
		return directoryUser{}, false
	}
	return user, true
}
