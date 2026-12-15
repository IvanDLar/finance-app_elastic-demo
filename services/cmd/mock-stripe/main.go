package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tel, err := telemetry.New(ctx, "mock-stripe")
	if err != nil {
		panic("telemetry initialization failed")
	}
	defer tel.Shutdown(context.Background())
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", tel.HTTP("GET /healthz", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, 200, map[string]string{"status": "ok"}) })))
	mux.Handle("POST /mock-stripe", tel.HTTP("POST /mock-stripe", http.HandlerFunc(mockStripe)))
	server := &http.Server{Addr: ":8084", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			tel.Log(ctx, slog.LevelError, "mock provider stopped")
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
}

func mockStripe(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Simulate string `json:"simulate"`
	}
	if httpx.Decode(r, &input) != nil || (input.Simulate != "success" && input.Simulate != "decline") {
		httpx.Error(w, 400, "invalid mock request")
		return
	}
	if input.Simulate == "decline" {
		httpx.JSON(w, 402, map[string]string{"status": "declined"})
		return
	}
	httpx.JSON(w, 200, map[string]string{"status": "succeeded"})
}
