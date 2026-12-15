package main

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
)

var (
	// ErrInvalidID identifies a malformed resource identifier.
	ErrInvalidID = errors.New("id must be a UUID")
	// ErrInvalidUser identifies missing mandatory User properties.
	ErrInvalidUser = errors.New("email and display_name are required")
)

// UsersHandler translates HTTP requests and responses for the Users API.
type UsersHandler struct {
	controller *UsersController
	tel        *telemetry.Service
}

// NewUsersHandler creates the HTTP boundary for the Users controller.
func NewUsersHandler(controller *UsersController, tel *telemetry.Service) *UsersHandler {
	return &UsersHandler{controller: controller, tel: tel}
}

// Health reports service readiness without exposing database details.
func (h *UsersHandler) Health(w http.ResponseWriter, r *http.Request) {
	if err := h.controller.Health(r.Context()); err != nil {
		httpx.Error(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// List returns all users to the gateway.
func (h *UsersHandler) List(w http.ResponseWriter, r *http.Request) {
	ctx, span := h.tel.StartSpan(r.Context(), "users.list")
	defer span.End()
	results, err := h.controller.List(ctx)
	if err != nil {
		h.tel.Fail(ctx, span, "list users failed", err)
		httpx.Error(w, http.StatusInternalServerError, "could not list users")
		return
	}
	httpx.JSON(w, http.StatusOK, results)
}

// Get returns one user or a client-safe error response.
func (h *UsersHandler) Get(w http.ResponseWriter, r *http.Request) {
	ctx, span := h.tel.StartSpan(r.Context(), "users.get")
	defer span.End()
	result, err := h.controller.Get(ctx, r.PathValue("id"))
	switch {
	case errors.Is(err, ErrInvalidID):
		httpx.Error(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		httpx.Error(w, http.StatusNotFound, "user not found")
	case err != nil:
		h.tel.Fail(ctx, span, "get user failed", err)
		httpx.Error(w, http.StatusInternalServerError, "could not load user")
	default:
		httpx.JSON(w, http.StatusOK, result)
	}
}

// Create decodes client input and delegates user creation to the controller.
func (h *UsersHandler) Create(w http.ResponseWriter, r *http.Request) {
	ctx, span := h.tel.StartSpan(r.Context(), "users.create")
	defer span.End()
	var input CreateUserInput
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	result, err := h.controller.Create(ctx, input)
	switch {
	case errors.Is(err, ErrInvalidUser):
		httpx.Error(w, http.StatusBadRequest, err.Error())
	case err != nil:
		h.tel.Fail(ctx, span, "create user failed", err)
		httpx.Error(w, http.StatusInternalServerError, "could not create user")
	default:
		httpx.JSON(w, http.StatusCreated, result)
	}
}
