package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/paymentqueue"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"github.com/segmentio/kafka-go"
)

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
	usersURL    string
	moneyURL    string
	paymentsURL string
	producer    *kafka.Writer
	queue       *paymentqueue.Queue
	demoRemote  bool
	client      *http.Client
	tel         *telemetry.Service
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tel, err := telemetry.New(ctx, envOr("OTEL_SERVICE_NAME", "external-communications"))
	if err != nil {
		panic(fmt.Errorf("initialize telemetry: %w", err))
	}
	defer func() { _ = tel.Shutdown(context.Background()) }()
	app := &application{
		usersURL:    strings.TrimRight(envOr("USERS_URL", "http://users:8081"), "/"),
		moneyURL:    strings.TrimRight(envOr("MONEY_URL", "http://money:8082"), "/"),
		paymentsURL: strings.TrimRight(envOr("PAYMENTS_URL", "http://payments:8083"), "/"),
		producer:    &kafka.Writer{Addr: kafka.TCP(envOr("KAFKA_BROKER", "kafka:9092")), Topic: envOr("PAYMENTS_TOPIC", "payment-requests"), Balancer: &kafka.Hash{}, RequiredAcks: kafka.RequireAll, BatchTimeout: 25 * time.Millisecond},
		client:      tel.Client(),
		tel:         tel,
	}
	if queueURL := os.Getenv("PAYMENTS_QUEUE_URL"); queueURL != "" {
		queue, err := paymentqueue.New(ctx, queueURL)
		if err != nil {
			panic(fmt.Errorf("initialize payment FIFO queue: %w", err))
		}
		app.queue = queue
		app.producer = nil
	} else {
		defer app.producer.Close()
	}
	app.demoRemote = os.Getenv("PAYMENTS_DEMO_REMOTE") == "true"
	if app.demoRemote && !app.accountProfilesEnabled() {
		panic("remote payment demo requires authenticated accounts")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready-local", readyLocal)
	mux.Handle("GET /healthz", tel.HTTP("GET /healthz", http.HandlerFunc(app.health)))
	mux.Handle("GET /api/users", tel.HTTP("GET /api/users", http.HandlerFunc(app.listUsers)))
	app.registerSharedRoutes(mux)
	app.registerInsightsRoutes(mux)
	mux.Handle("GET /api/transactions", tel.HTTP("GET /api/transactions", http.HandlerFunc(app.listTransactions)))
	mux.Handle("POST /api/transactions", tel.HTTP("POST /api/transactions", http.HandlerFunc(app.createTransaction)))
	mux.Handle("GET /api/transactions/{id}", tel.HTTP("GET /api/transactions/{id}", http.HandlerFunc(app.getTransaction)))
	mux.Handle("PATCH /api/transactions/{id}", tel.HTTP("PATCH /api/transactions/{id}", http.HandlerFunc(app.updateTransaction)))
	mux.Handle("DELETE /api/transactions/{id}", tel.HTTP("DELETE /api/transactions/{id}", http.HandlerFunc(app.deleteTransaction)))
	mux.Handle("GET /api/store/products", app.tel.HTTPWithoutQuery("GET /api/store/products", http.HandlerFunc(app.storeProducts)))
	mux.Handle("POST /api/store/checkout", app.tel.HTTPWithoutQuery("POST /api/store/checkout", http.HandlerFunc(app.storeCheckout)))
	mux.Handle("POST /api/store/premium/cancel", app.tel.HTTPWithoutQuery("POST /api/store/premium/cancel", http.HandlerFunc(app.storeCancel)))
	mux.Handle("GET /api/store/orders", app.safeStoreQuery("GET /api/store/orders", "/v1/store/orders"))
	mux.Handle("GET /api/store/premium", app.safeStoreQuery("GET /api/store/premium", "/v1/store/premium"))
	mux.Handle("GET /api/store/checkout/status", app.safeStoreQuery("GET /api/store/checkout/status", "/v1/store/checkout/status"))

	if app.demoRemote {
		mux.HandleFunc("GET /api/store/checkout/demo", app.remoteDemo)
		mux.HandleFunc("POST /api/store/checkout/demo", app.remoteDemo)
	} else if app.accountProfilesEnabled() {
		demo := &paymentdemo.Simulation{}
		mux.HandleFunc("GET /api/store/checkout/demo", func(w http.ResponseWriter, r *http.Request) {
			httpx.JSON(w, http.StatusOK, demo.Status(time.Now()))
		})
		mux.HandleFunc("POST /api/store/checkout/demo", demo.ChangeMode)
		demoDone := make(chan struct{})
		go func() {
			defer close(demoDone)
			runSimulation(demo, ctx, app)
		}()
		defer func() { <-demoDone }()
	}

	server := &http.Server{Addr: ":" + envOr("PORT", "8080"), Handler: cors(app.accountAccessMiddleware(mux)), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		tel.Log(context.Background(), slog.LevelInfo, "external communications listening", "address", server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			tel.Log(context.Background(), slog.LevelError, "gateway stopped unexpectedly", "error", err.Error())
			stop()
		}
	}()
	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
}

// readyLocal reports that this gateway process is accepting requests.
func readyLocal(w http.ResponseWriter, r *http.Request) {
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

func (a *application) health(w http.ResponseWriter, r *http.Request) {
	usersStatus, err := a.checkHealth(r.Context(), a.usersURL)
	if err != nil || usersStatus != http.StatusOK {
		httpx.Error(w, http.StatusServiceUnavailable, "users service unavailable")
		return
	}
	moneyStatus, err := a.checkHealth(r.Context(), a.moneyURL)
	if err != nil || moneyStatus != http.StatusOK {
		httpx.Error(w, http.StatusServiceUnavailable, "money service unavailable")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// listUsers proxies user selection data from the Users service.
func (a *application) listUsers(w http.ResponseWriter, r *http.Request) {
	a.forward(w, r, "gateway.users.list", http.MethodGet, a.usersURL+"/v1/users", nil)
}

// listTransactions proxies a user's transactions from the Money service.
func (a *application) listTransactions(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("user_id")
	if userID == "" {
		httpx.Error(w, http.StatusBadRequest, "user_id is required")
		return
	}
	a.forward(w, r, "gateway.transactions.list", http.MethodGet, a.moneyURL+"/v1/transactions?user_id="+url.QueryEscape(userID), nil)
}

// getTransaction proxies one transaction lookup to the Money service.
func (a *application) getTransaction(w http.ResponseWriter, r *http.Request) {
	a.forward(w, r, "gateway.transaction.get", http.MethodGet, a.moneyURL+"/v1/transactions/"+url.PathEscape(r.PathValue("id")), nil)
}

// createTransaction validates ownership through Users before forwarding to Money.
func (a *application) createTransaction(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartSpan(r.Context(), "gateway.transaction.create")
	defer span.End()
	var input transactionInput
	if err := httpx.Decode(r, &input); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	if input.UserID == "" {
		httpx.Error(w, http.StatusBadRequest, "user_id is required")
		return
	}
	// Cross-service validation makes the Users → Gateway → Money dependency visible in one trace.
	status, _, err := a.call(ctx, http.MethodGet, a.usersURL+"/v1/users/"+url.PathEscape(input.UserID), nil)
	if err != nil {
		a.tel.Fail(ctx, span, "user validation failed", err)
		httpx.Error(w, http.StatusBadGateway, "users service unavailable")
		return
	}
	if status == http.StatusNotFound {
		httpx.Error(w, http.StatusBadRequest, "user does not exist")
		return
	}
	if status < 200 || status >= 300 {
		httpx.Error(w, http.StatusBadGateway, "users service rejected validation")
		return
	}
	body, _ := json.Marshal(input)
	a.forwardWithContext(w, r.WithContext(ctx), "gateway.transaction.create.money", http.MethodPost, a.moneyURL+"/v1/transactions", body)
}

// updateTransaction forwards a bounded JSON payload to the Money service.
func (a *application) updateTransaction(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartSpan(r.Context(), "gateway.transaction.update")
	defer span.End()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil || !json.Valid(body) {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	a.forwardWithContext(w, r.WithContext(ctx), "gateway.transaction.update.money", http.MethodPatch, a.moneyURL+"/v1/transactions/"+url.PathEscape(r.PathValue("id")), body)
}

// deleteTransaction forwards transaction deletion to the Money service.
func (a *application) deleteTransaction(w http.ResponseWriter, r *http.Request) {
	a.forward(w, r, "gateway.transaction.delete", http.MethodDelete, a.moneyURL+"/v1/transactions/"+url.PathEscape(r.PathValue("id")), nil)
}

// forward starts a gateway span before delegating an upstream request.
func (a *application) forward(w http.ResponseWriter, r *http.Request, operation, method, destination string, body []byte) {
	a.forwardWithContext(w, r, operation, method, destination, body)
}

// forwardWithContext preserves the parent trace while writing an upstream response.
func (a *application) forwardWithContext(w http.ResponseWriter, r *http.Request, operation, method, destination string, body []byte) {
	ctx, span := a.tel.StartSpan(r.Context(), operation)
	defer span.End()
	status, response, err := a.call(ctx, method, destination, body)
	if err != nil {
		a.tel.Fail(ctx, span, "upstream request failed", err)
		httpx.Error(w, http.StatusBadGateway, "upstream service unavailable")
		return
	}
	a.tel.SetHTTPStatus(span, status)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(response)
}

// call is the gateway's trace-propagating, bounded upstream HTTP client.
func (a *application) call(ctx context.Context, method, destination string, body []byte) (int, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, method, destination, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	if len(body) > 0 {
		request.Header.Set("Content-Type", "application/json")
	}
	if access, ok := ctx.Value(accountAccessKey{}).(accountAccess); ok &&
		strings.HasPrefix(destination, a.moneyURL+"/v1/transactions/") &&
		(method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete) {
		request.Header.Set(demoActorHeader, access.actor)
	}
	response, err := a.client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return 0, nil, err
	}
	return response.StatusCode, payload, nil
}

// checkHealth returns the upstream service health response code.
func (a *application) checkHealth(ctx context.Context, serviceURL string) (int, error) {
	status, _, err := a.call(ctx, http.MethodGet, serviceURL+"/healthz", nil)
	return status, err
}

// cors admits the React UI and W3C trace headers during local development.
func cors(next http.Handler) http.Handler {
	origin := envOr("CLIENT_ORIGIN", "http://localhost:3000")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Traceparent, Tracestate, X-Demo-User-ID")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
