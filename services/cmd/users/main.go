package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/example/finance-apm-demo/services/internal/telemetry"
)

// main composes the Users service layers and manages graceful shutdown.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tel, err := telemetry.New(ctx, envOr("OTEL_SERVICE_NAME", "users"))
	if err != nil {
		panic(fmt.Errorf("initialize telemetry: %w", err))
	}
	defer func() { _ = tel.Shutdown(context.Background()) }()

	databaseURL := envOr("DATABASE_URL", "postgres://users:users@users-db:5432/users?sslmode=disable")
	tel.ConfigurePostgres(databaseURL)
	gateway, err := OpenUsersGateway(ctx, databaseURL, tel)
	if err != nil {
		panic(fmt.Errorf("connect users database: %w", err))
	}
	defer gateway.Close()
	if _, err := gateway.db.ExecContext(ctx, `ALTER TABLE users ADD COLUMN IF NOT EXISTS recent_page_size SMALLINT NOT NULL DEFAULT 10 CHECK (recent_page_size IN (5,10,25,50))`); err != nil {
		tel.OperationError(ctx, "preferences.migrate", "database_unavailable")
		panic("unable to initialize user preferences")
	}
	// Existing demo volumes predate the second account in users-init.sql.
	if _, err := gateway.db.ExecContext(ctx, `INSERT INTO users (id, email, display_name)
		VALUES ('00000000-0000-0000-0000-000000000002', 'blair@example.test', 'Blair Chen')
		ON CONFLICT DO NOTHING`); err != nil {
		panic(fmt.Errorf("seed second demo user: %w", err))
	}
	if err := gateway.initializeAccounts(); err != nil {
		panic(fmt.Errorf("initialize account identities: %w", err))
	}
	controller := NewUsersController(gateway)
	handler := NewUsersHandler(controller, tel)

	mux := http.NewServeMux()
	mux.Handle("POST /v1/account/resolve", tel.HTTPWithoutQuery("POST /v1/account/resolve", http.HandlerFunc(handler.ResolveAccount)))
	mux.Handle("POST /v1/account/lookup", tel.HTTPWithoutQuery("POST /v1/account/lookup", http.HandlerFunc(handler.LookupAccount)))
	for _, pattern := range []string{"GET /v1/me/preferences", "PATCH /v1/me/preferences"} {
		mux.Handle(pattern, tel.HTTPWithoutQuery(pattern, http.HandlerFunc(handler.Preferences)))
	}
	mux.Handle("GET /healthz", tel.HTTP("GET /healthz", http.HandlerFunc(handler.Health)))
	mux.Handle("GET /v1/users", tel.HTTP("GET /v1/users", http.HandlerFunc(handler.List)))
	mux.Handle("POST /v1/users", tel.HTTP("POST /v1/users", http.HandlerFunc(handler.Create)))
	mux.Handle("GET /v1/users/{id}", tel.HTTP("GET /v1/users/{id}", http.HandlerFunc(handler.Get)))

	server := &http.Server{Addr: ":" + envOr("PORT", "8081"), Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		tel.Log(context.Background(), slog.LevelInfo, "users service listening", "address", server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			tel.Log(context.Background(), slog.LevelError, "users server stopped unexpectedly", "error", err.Error())
			stop()
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
}

// envOr returns an environment value or a local-development default.
func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
