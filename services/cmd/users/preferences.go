package main

import (
	"database/sql"
	"errors"
	"net/http"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/google/uuid"
)

type preferences struct {
	RecentPageSize int `json:"recent_page_size"`
}

func (h *UsersHandler) Preferences(w http.ResponseWriter, r *http.Request) {
	operation := "preferences.read"
	if r.Method == http.MethodPatch {
		operation = "preferences.update"
	}
	actor, err := uuid.Parse(r.Header.Get("X-Demo-User-ID"))
	if err != nil || len(r.Header.Values("X-Demo-User-ID")) != 1 {
		h.tel.OperationError(r.Context(), operation, "invalid_actor")
		httpx.Error(w, http.StatusBadRequest, "select a demo user")
		return
	}
	var result preferences
	if r.Method == http.MethodPatch {
		if err := httpx.Decode(r, &result); err != nil {
			h.tel.OperationError(r.Context(), operation, "invalid_payload")
			httpx.Error(w, http.StatusBadRequest, "invalid preferences")
			return
		}
		switch result.RecentPageSize {
		case 5, 10, 25, 50:
		default:
			h.tel.OperationError(r.Context(), operation, "invalid_page_size")
			httpx.Error(w, http.StatusBadRequest, "choose 5, 10, 25 or 50 transactions per page")
			return
		}
	}
	ctx, span := h.tel.StartDatabaseSpan(r.Context(), "users", operation)
	defer span.End()
	db := h.controller.gateway.db
	if r.Method == http.MethodPatch {
		err = db.QueryRowContext(ctx, "UPDATE users SET recent_page_size=$2, updated_at=NOW() WHERE id=$1 RETURNING recent_page_size", actor, result.RecentPageSize).Scan(&result.RecentPageSize)
	} else {
		err = db.QueryRowContext(ctx, "SELECT recent_page_size FROM users WHERE id=$1", actor).Scan(&result.RecentPageSize)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		h.tel.OperationError(ctx, operation, "unknown_actor")
		httpx.Error(w, http.StatusNotFound, "user not found")
	case err != nil:
		h.tel.OperationError(ctx, operation, "database_error")
		httpx.Error(w, http.StatusInternalServerError, "could not access preferences")
	default:
		httpx.JSON(w, http.StatusOK, result)
	}
}
