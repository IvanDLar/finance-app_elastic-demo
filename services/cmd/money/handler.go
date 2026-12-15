package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
)

// MoneyHandler translates HTTP requests into Money controller operations.
type MoneyHandler struct {
	controller *MoneyController
	tel        *telemetry.Service
}

// NewMoneyHandler creates the HTTP boundary for Money operations.
func NewMoneyHandler(controller *MoneyController, tel *telemetry.Service) *MoneyHandler {
	return &MoneyHandler{controller: controller, tel: tel}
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

// Get returns one transaction.
func (h *MoneyHandler) Get(w http.ResponseWriter, r *http.Request) {
	ctx, span := h.tel.StartSpan(r.Context(), "money.transaction.get")
	defer span.End()
	result, err := h.controller.Get(ctx, r.PathValue("id"))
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
	var input transactionInput
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	result, err := h.controller.Update(ctx, r.PathValue("id"), input)
	h.respond(ctx, w, result, err, http.StatusOK, "update transaction failed")
}

// Delete removes one transaction.
func (h *MoneyHandler) Delete(w http.ResponseWriter, r *http.Request) {
	ctx, span := h.tel.StartSpan(r.Context(), "money.transaction.delete")
	defer span.End()
	err := h.controller.Delete(ctx, r.PathValue("id"))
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
