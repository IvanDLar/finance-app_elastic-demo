package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"go.opentelemetry.io/otel/trace"
)

type transaction struct {
	ID              string    `json:"id"`
	UserID          string    `json:"user_id"`
	Description     string    `json:"description"`
	Payee           string    `json:"payee"`
	Amount          string    `json:"amount"`
	Currency        string    `json:"currency"`
	Category        string    `json:"category"`
	TransactionDate string    `json:"transaction_date"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type transactionInput struct {
	UserID          string  `json:"user_id"`
	Description     string  `json:"description"`
	Payee           *string `json:"payee,omitempty"`
	Amount          string  `json:"amount"`
	Currency        string  `json:"currency"`
	Category        string  `json:"category"`
	TransactionDate string  `json:"transaction_date"`
}

type application struct {
	db  *sql.DB
	tel *telemetry.Service
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tel, err := telemetry.New(ctx, envOr("OTEL_SERVICE_NAME", "money"))
	if err != nil {
		panic(fmt.Errorf("initialize telemetry: %w", err))
	}
	defer func() { _ = tel.Shutdown(context.Background()) }()
	databaseURL := envOr("DATABASE_URL", "postgres://money:money@money-db:5432/money?sslmode=disable")
	tel.ConfigurePostgres(databaseURL)
	db, err := openDatabase(ctx, databaseURL)
	if err != nil {
		panic(fmt.Errorf("connect money database: %w", err))
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, `ALTER TABLE transactions ADD COLUMN IF NOT EXISTS payee TEXT NOT NULL DEFAULT ''`); err != nil {
		panic(fmt.Errorf("migrate transaction payee: %w", err))
	}
	gateway := &application{db: db, tel: tel}
	if err := gateway.installSharedMigrations(ctx); err != nil {
		panic(fmt.Errorf("initialize shared spaces: %w", err))
	}
	if err := gateway.installAnalyticsOutbox(ctx); err != nil {
		panic(fmt.Errorf("initialize analytics outbox: %w", err))
	}
	if endpoint := os.Getenv("ELASTICSEARCH_URL"); endpoint != "" {
		go gateway.runAnalyticsPublisher(ctx, endpoint, envOr("ANALYTICS_INDEX", "finance-transactions"))
	}
	controller := NewMoneyController(gateway)
	handler := NewMoneyHandler(controller, tel, os.Getenv("COINLEAF_COGNITO_ISSUER") != "")

	mux := http.NewServeMux()
	mux.Handle("GET /healthz", tel.HTTP("GET /healthz", http.HandlerFunc(handler.Health)))
	mux.Handle("GET /v1/transactions", tel.HTTP("GET /v1/transactions", http.HandlerFunc(handler.List)))
	mux.Handle("POST /v1/transactions/query", tel.HTTPWithoutQuery("POST /v1/transactions/query", http.HandlerFunc(gateway.queryTransactions)))
	mux.Handle("POST /v1/transactions", tel.HTTP("POST /v1/transactions", http.HandlerFunc(handler.Create)))
	mux.Handle("GET /v1/transactions/{id}", tel.HTTP("GET /v1/transactions/{id}", http.HandlerFunc(handler.Get)))
	mux.Handle("PATCH /v1/transactions/{id}", tel.HTTP("PATCH /v1/transactions/{id}", http.HandlerFunc(handler.Update)))
	mux.Handle("DELETE /v1/transactions/{id}", tel.HTTP("DELETE /v1/transactions/{id}", http.HandlerFunc(handler.Delete)))
	handler.RegisterShared(mux)

	server := &http.Server{Addr: ":" + envOr("PORT", "8082"), Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		tel.Log(context.Background(), slog.LevelInfo, "money service listening", "address", server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			tel.Log(context.Background(), slog.LevelError, "money server stopped unexpectedly", "error", err.Error())
			stop()
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
}

func (a *application) health(w http.ResponseWriter, r *http.Request) {
	if err := a.db.PingContext(r.Context()); err != nil {
		httpx.Error(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// listTransactions validates ownership and returns that user's transactions.
func (a *application) listTransactions(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartSpan(r.Context(), "money.transactions.list")
	defer span.End()
	userID := r.URL.Query().Get("user_id")
	if _, err := uuid.Parse(userID); err != nil {
		httpx.Error(w, http.StatusBadRequest, "user_id must be a UUID")
		return
	}
	results, err := a.findTransactions(ctx, userID)
	if err != nil {
		a.tel.Fail(ctx, span, "list transactions failed", err)
		httpx.Error(w, http.StatusInternalServerError, "could not list transactions")
		return
	}
	httpx.JSON(w, http.StatusOK, results)
}

// getTransaction returns a single transaction by its UUID.
func (a *application) getTransaction(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartSpan(r.Context(), "money.transaction.get")
	defer span.End()
	result, err := a.lookupTransaction(ctx, r.PathValue("id"), uuid.NullUUID{})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "transaction not found")
		return
	}
	if err != nil {
		a.tel.Fail(ctx, span, "get transaction failed", err)
		httpx.Error(w, http.StatusInternalServerError, "could not load transaction")
		return
	}
	httpx.JSON(w, http.StatusOK, result)
}

// createTransaction validates a transaction before persisting it.
func (a *application) createTransaction(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartSpan(r.Context(), "money.transaction.create")
	defer span.End()
	input, ok := decodeAndValidate(w, r)
	if !ok {
		return
	}
	result := transaction{ID: uuid.NewString(), UserID: input.UserID, Description: input.Description, Payee: payeeValue(input.Payee), Amount: input.Amount, Currency: input.Currency, Category: input.Category, TransactionDate: input.TransactionDate}
	if err := a.insertTransaction(ctx, &result); err != nil {
		a.tel.Fail(ctx, span, "create transaction failed", err)
		httpx.Error(w, http.StatusInternalServerError, "could not create transaction")
		return
	}
	httpx.JSON(w, http.StatusCreated, result)
}

// updateTransaction replaces the editable fields of an existing transaction.
func (a *application) updateTransaction(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartSpan(r.Context(), "money.transaction.update")
	defer span.End()
	input, ok := decodeAndValidate(w, r)
	if !ok {
		return
	}
	result, err := a.replaceTransaction(ctx, r.PathValue("id"), input, uuid.NullUUID{})
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "transaction not found")
		return
	}
	if err != nil {
		a.tel.Fail(ctx, span, "update transaction failed", err)
		httpx.Error(w, http.StatusInternalServerError, "could not update transaction")
		return
	}
	httpx.JSON(w, http.StatusOK, result)
}

// deleteTransaction removes an existing transaction after ID validation.
func (a *application) deleteTransaction(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartSpan(r.Context(), "money.transaction.delete")
	defer span.End()
	id := r.PathValue("id")
	if _, err := uuid.Parse(id); err != nil {
		httpx.Error(w, http.StatusBadRequest, "id must be a UUID")
		return
	}
	ctx, dbSpan := a.dbSpan(ctx, "DELETE transaction")
	defer dbSpan.End()
	result, err := a.db.ExecContext(ctx, `DELETE FROM transactions WHERE id = $1`, id)
	if err != nil {
		dbSpan.RecordError(err)
		httpx.Error(w, http.StatusInternalServerError, "could not delete transaction")
		return
	}
	count, err := result.RowsAffected()
	if err != nil {
		httpx.Error(w, http.StatusInternalServerError, "could not delete transaction")
		return
	}
	if count == 0 {
		httpx.Error(w, http.StatusNotFound, "transaction not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeAndValidate(w http.ResponseWriter, r *http.Request) (transactionInput, bool) {
	var input transactionInput
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON payload")
		return input, false
	}
	if _, err := uuid.Parse(input.UserID); err != nil {
		httpx.Error(w, http.StatusBadRequest, "user_id must be a UUID")
		return input, false
	}
	if strings.TrimSpace(input.Description) == "" || strings.TrimSpace(input.Amount) == "" {
		httpx.Error(w, http.StatusBadRequest, "description and amount are required")
		return input, false
	}
	if amount, err := strconv.ParseFloat(input.Amount, 64); err != nil || amount == 0 {
		httpx.Error(w, http.StatusBadRequest, "amount must be a non-zero decimal")
		return input, false
	}
	if input.Currency == "" {
		input.Currency = "USD"
	}
	input.Currency = strings.ToUpper(input.Currency)
	if len(input.Currency) != 3 {
		httpx.Error(w, http.StatusBadRequest, "currency must be a three-letter code")
		return input, false
	}
	if input.Category == "" {
		input.Category = "general"
	}
	if input.TransactionDate == "" {
		input.TransactionDate = time.Now().Format(time.DateOnly)
	}
	if _, err := time.Parse(time.DateOnly, input.TransactionDate); err != nil {
		httpx.Error(w, http.StatusBadRequest, "transaction_date must be YYYY-MM-DD")
		return input, false
	}
	return input, true
}

// findTransactions maps ordered database rows into transaction entities.
func (a *application) findTransactions(ctx context.Context, userID string) ([]transaction, error) {
	ctx, span := a.dbSpan(ctx, "SELECT transactions")
	defer span.End()
	rows, err := a.db.QueryContext(ctx, `
SELECT id, user_id, description, payee, amount::text, currency, category, transaction_date::text, created_at, updated_at
FROM transactions WHERE user_id = $1 ORDER BY transaction_date DESC, created_at DESC`, userID)
	if err != nil {
		span.RecordError(err)
		return nil, err
	}
	defer rows.Close()
	results := make([]transaction, 0)
	for rows.Next() {
		result, err := scanTransaction(rows)
		if err != nil {
			span.RecordError(err)
			return nil, err
		}
		results = append(results, result)
	}
	return results, rows.Err()
}

// lookupTransaction maps one database row into a transaction entity.
func (a *application) lookupTransaction(ctx context.Context, id string, owner uuid.NullUUID) (transaction, error) {
	ctx, span := a.dbSpan(ctx, "SELECT transaction")
	defer span.End()
	var result transaction
	err := a.db.QueryRowContext(ctx, `
SELECT id, user_id, description, payee, amount::text, currency, category, transaction_date::text, created_at, updated_at
FROM transactions WHERE id = $1 AND ($2::uuid IS NULL OR user_id = $2)`, id, owner).Scan(&result.ID, &result.UserID, &result.Description, &result.Payee, &result.Amount, &result.Currency, &result.Category, &result.TransactionDate, &result.CreatedAt, &result.UpdatedAt)
	if err != nil {
		span.RecordError(err)
	}
	return result, err
}

// insertTransaction persists a new transaction entity.
func (a *application) insertTransaction(ctx context.Context, result *transaction) error {
	ctx, span := a.dbSpan(ctx, "INSERT transaction")
	defer span.End()
	return a.db.QueryRowContext(ctx, `
INSERT INTO transactions (id, user_id, description, payee, amount, currency, category, transaction_date)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING created_at, updated_at`, result.ID, result.UserID, result.Description, result.Payee, result.Amount, result.Currency, result.Category, result.TransactionDate).Scan(&result.CreatedAt, &result.UpdatedAt)
}

// replaceTransaction updates a transaction and returns its database-authoritative state.
func (a *application) replaceTransaction(ctx context.Context, id string, input transactionInput, owner uuid.NullUUID) (transaction, error) {
	ctx, span := a.dbSpan(ctx, "UPDATE transaction")
	defer span.End()
	var result transaction
	err := a.db.QueryRowContext(ctx, `
UPDATE transactions SET description = $2, amount = $3, currency = $4, category = $5, transaction_date = $6, payee = COALESCE($7, payee), updated_at = NOW()
WHERE id = $1 AND ($8::uuid IS NULL OR user_id = $8)
RETURNING id, user_id, description, payee, amount::text, currency, category, transaction_date::text, created_at, updated_at`, id, input.Description, input.Amount, input.Currency, input.Category, input.TransactionDate, input.Payee, owner).
		Scan(&result.ID, &result.UserID, &result.Description, &result.Payee, &result.Amount, &result.Currency, &result.Category, &result.TransactionDate, &result.CreatedAt, &result.UpdatedAt)
	if err != nil {
		span.RecordError(err)
	}
	return result, err
}

type rowScanner interface{ Scan(...any) error }

// scanTransaction is the mapper from a PostgreSQL result into a transaction entity.
func scanTransaction(scanner rowScanner) (transaction, error) {
	var result transaction
	err := scanner.Scan(&result.ID, &result.UserID, &result.Description, &result.Payee, &result.Amount, &result.Currency, &result.Category, &result.TransactionDate, &result.CreatedAt, &result.UpdatedAt)
	return result, err
}

// dbSpan keeps database telemetry attributes out of the gateway query methods.
func (a *application) dbSpan(ctx context.Context, operation string) (context.Context, trace.Span) {
	return a.tel.StartDatabaseSpan(ctx, "money", operation)
}

func openDatabase(ctx context.Context, url string) (*sql.DB, error) {
	db, err := sql.Open("postgres", url)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	for attempt := 0; attempt < 30; attempt++ {
		if err := db.PingContext(ctx); err == nil {
			return db, nil
		}
		select {
		case <-ctx.Done():
			db.Close()
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	db.Close()
	return nil, errors.New("database did not become available")
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
