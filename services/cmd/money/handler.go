package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"github.com/google/uuid"
)

// MoneyHandler translates HTTP requests into Money controller operations.
type MoneyHandler struct {
	controller   *MoneyController
	tel          *telemetry.Service
	requireOwner bool
}

// NewMoneyHandler creates the HTTP boundary for Money operations.
func NewMoneyHandler(controller *MoneyController, tel *telemetry.Service, requireOwner bool) *MoneyHandler {
	return &MoneyHandler{controller: controller, tel: tel, requireOwner: requireOwner}
}

// Health reports database readiness.
func (h *MoneyHandler) Health(w http.ResponseWriter, r *http.Request) {
	if err := h.controller.Health(r.Context()); err != nil {
		httpx.Error(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// List returns one user's transactions.
func (h *MoneyHandler) List(w http.ResponseWriter, r *http.Request) {
	ctx, span := h.tel.StartSpan(r.Context(), "money.transactions.list")
	defer span.End()
	result, err := h.controller.List(ctx, r.URL.Query().Get("user_id"))
	h.respond(ctx, w, result, err, http.StatusOK, "list transactions failed")
}

// personalOwner accepts the resolved actor forwarded by the private gateway.
// Local Money callers retain the original transaction-by-ID behavior.
func (h *MoneyHandler) personalOwner(w http.ResponseWriter, r *http.Request) (uuid.NullUUID, bool) {
	if !h.requireOwner {
		return uuid.NullUUID{}, true
	}
	values := r.Header.Values("X-Demo-User-ID")
	if len(values) == 1 {
		if id, err := uuid.Parse(values[0]); err == nil {
			return uuid.NullUUID{UUID: id, Valid: true}, true
		}
	}
	httpx.Error(w, http.StatusUnauthorized, "transaction owner required")
	return uuid.NullUUID{}, false
}

// Get returns one transaction.
func (h *MoneyHandler) Get(w http.ResponseWriter, r *http.Request) {
	ctx, span := h.tel.StartSpan(r.Context(), "money.transaction.get")
	defer span.End()
	owner, ok := h.personalOwner(w, r)
	if !ok {
		return
	}
	result, err := h.controller.Get(ctx, r.PathValue("id"), owner)
	h.respond(ctx, w, result, err, http.StatusOK, "get transaction failed")
}

// Create decodes and persists a transaction.
func (h *MoneyHandler) Create(w http.ResponseWriter, r *http.Request) {
	ctx, span := h.tel.StartSpan(r.Context(), "money.transaction.create")
	defer span.End()
	var input transactionInput
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	result, err := h.controller.Create(ctx, input)
	h.respond(ctx, w, result, err, http.StatusCreated, "create transaction failed")
}

// Update decodes and replaces a transaction.
func (h *MoneyHandler) Update(w http.ResponseWriter, r *http.Request) {
	ctx, span := h.tel.StartSpan(r.Context(), "money.transaction.update")
	defer span.End()
	owner, ok := h.personalOwner(w, r)
	if !ok {
		return
	}
	var input transactionInput
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if owner.Valid {
		id, err := uuid.Parse(input.UserID)
		if err != nil || id != owner.UUID {
			httpx.Error(w, http.StatusForbidden, "transaction owner mismatch")
			return
		}
	}
	result, err := h.controller.Update(ctx, r.PathValue("id"), input, owner)
	h.respond(ctx, w, result, err, http.StatusOK, "update transaction failed")
}

// Delete removes one transaction.
func (h *MoneyHandler) Delete(w http.ResponseWriter, r *http.Request) {
	ctx, span := h.tel.StartSpan(r.Context(), "money.transaction.delete")
	defer span.End()
	owner, ok := h.personalOwner(w, r)
	if !ok {
		return
	}
	err := h.controller.Delete(ctx, r.PathValue("id"), owner)
	if err == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	h.respondError(ctx, span, w, err, "delete transaction failed")
}
func (h *MoneyHandler) respond(ctx context.Context, w http.ResponseWriter, value any, err error, status int, failure string) {
	if err != nil {
		h.respondError(ctx, nil, w, err, failure)
		return
	}
	httpx.JSON(w, status, value)
}
func (h *MoneyHandler) respondError(ctx context.Context, _ any, w http.ResponseWriter, err error, failure string) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		httpx.Error(w, http.StatusNotFound, "transaction not found")
	case errors.Is(err, ErrInvalidUserID), errors.Is(err, ErrInvalidTransactionID), errors.Is(err, ErrInvalidTransaction), errors.Is(err, ErrInvalidAmount), errors.Is(err, ErrInvalidCurrency), errors.Is(err, ErrInvalidDate):
		httpx.Error(w, http.StatusBadRequest, err.Error())
	default:
		h.tel.Log(ctx, 8, failure, "error", err.Error())
		httpx.Error(w, http.StatusInternalServerError, "transaction operation failed")
	}
}
