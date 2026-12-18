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
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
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
	mux.Handle("POST /mock-stripe", tel.HTTP("POST /mock-stripe", mockStripe(tel)))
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

func mockStripe(tel *telemetry.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Simulate string `json:"simulate"`
		}
		if httpx.Decode(r, &input) != nil {
			httpx.Error(w, http.StatusBadRequest, "invalid mock request")
			return
		}
		switch input.Simulate {
		case "success":
			httpx.JSON(w, http.StatusOK, map[string]string{"status": "succeeded"})
		case "decline":
			httpx.JSON(w, http.StatusPaymentRequired, map[string]string{"status": "declined"})
		case paymentdemo.ProviderUnavailable:
			tel.OperationError(r.Context(), "mock-stripe.charge", "simulated_provider_unavailable")
			httpx.Error(w, http.StatusServiceUnavailable, "mock payment provider unavailable")
		default:
			httpx.Error(w, http.StatusBadRequest, "invalid mock request")
		}
	}
}
