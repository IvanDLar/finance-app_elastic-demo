package main

import (
	"database/sql"
	"errors"
	"net/http"
	"net/mail"
	"strings"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/google/uuid"
)

type accountIdentity struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
	Email   string `json:"email"`
}

// initializeAccounts upgrades existing volumes without changing the seeded profiles.
func (g *UsersGateway) initializeAccounts() error {
	_, err := g.db.Exec(`ALTER TABLE users ADD COLUMN IF NOT EXISTS identity_issuer TEXT;
ALTER TABLE users ADD COLUMN IF NOT EXISTS identity_subject TEXT;
CREATE UNIQUE INDEX IF NOT EXISTS users_identity_key ON users(identity_issuer, identity_subject)
WHERE identity_issuer IS NOT NULL AND identity_subject IS NOT NULL;`)
	return err
}

func (h *UsersHandler) ResolveAccount(w http.ResponseWriter, r *http.Request) {
	var input accountIdentity
	if httpx.Decode(r, &input) != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid identity")
		return
	}
	input.Email = strings.ToLower(strings.TrimSpace(input.Email))
	email, err := mail.ParseAddress(input.Email)
	if err != nil || email.Address != input.Email || input.Issuer == "" || input.Subject == "" {
		httpx.Error(w, http.StatusBadRequest, "invalid identity")
		return
	}
	// The issuer and subject bind the account. A matching email can never claim a seed or another identity.
	var result User
	err = h.controller.gateway.db.QueryRowContext(r.Context(), `
SELECT id, email, display_name, tier, created_at FROM users
WHERE identity_issuer=$1 AND identity_subject=$2 AND email=$3`,
		input.Issuer, input.Subject, input.Email).
		Scan(&result.ID, &result.Email, &result.DisplayName, &result.Tier, &result.CreatedAt)
	if err == nil {
		w.Header().Set("Cache-Control", "no-store")
		httpx.JSON(w, http.StatusOK, result)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		httpx.Error(w, http.StatusInternalServerError, "could not resolve account")
		return
	}
	err = h.controller.gateway.db.QueryRowContext(r.Context(), `
INSERT INTO users (id, email, display_name, identity_issuer, identity_subject)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (identity_issuer, identity_subject) WHERE identity_issuer IS NOT NULL AND identity_subject IS NOT NULL
DO UPDATE SET email=EXCLUDED.email,
  display_name=CASE WHEN users.display_name=users.email THEN EXCLUDED.email ELSE users.display_name END,
  updated_at=NOW()
RETURNING id, email, display_name, tier, created_at`,
		uuid.NewString(), input.Email, input.Email, input.Issuer, input.Subject).
		Scan(&result.ID, &result.Email, &result.DisplayName, &result.Tier, &result.CreatedAt)
	if err != nil {
		httpx.Error(w, http.StatusConflict, "could not resolve account")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, result)
}

// LookupAccount returns an explicitly addressed registered account for invitations.
func (h *UsersHandler) LookupAccount(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Email string `json:"email"`
	}
	if httpx.Decode(r, &input) != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid email")
		return
	}
	var result User
	err := h.controller.gateway.db.QueryRowContext(r.Context(), `
SELECT id, email, display_name, tier, created_at FROM users
WHERE lower(email)=lower($1) AND identity_issuer IS NOT NULL AND identity_subject IS NOT NULL`,
		strings.TrimSpace(input.Email)).Scan(&result.ID, &result.Email, &result.DisplayName, &result.Tier, &result.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "account not found")
		return
	}
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "could not find account")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, result)
}
