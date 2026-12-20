package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/paymentqueue"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
	"github.com/segmentio/kafka-go"
)

type product struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	PriceCents  int    `json:"price_cents"`
	Currency    string `json:"currency"`
	Kind        string `json:"kind"`
}

var catalog = []product{
	{"premium-day", "Premium", "Premium access billed $1 per day (simulated).", 100, "USD", "subscription"},
	{"theme-pack", "Theme pack", "A simulated one-time theme purchase.", 499, "USD", "one_time"},
	{"insights-pack", "Insights pack", "A simulated one-time insights purchase.", 299, "USD", "one_time"},
	{"export-pack", "Export pack", "A simulated one-time export purchase.", 199, "USD", "one_time"},
}

type item struct {
	ProductID string `json:"product_id"`
	Quantity  int    `json:"quantity"`
}
type checkoutInput struct {
	UserID         string `json:"user_id"`
	Items          []item `json:"items"`
	IdempotencyKey string `json:"idempotency_key"`
	Simulate       string `json:"simulate,omitempty"`
}
type order struct {
	ID         string    `json:"id"`
	Status     string    `json:"status"`
	Currency   string    `json:"currency"`
	TotalCents int       `json:"total_cents"`
	Items      []item    `json:"items"`
	CreatedAt  time.Time `json:"created_at"`
}
type premium struct {
	Active          bool       `json:"active"`
	ExpiresAt       *time.Time `json:"expires_at"`
	NextBillingAt   *time.Time `json:"next_billing_at"`
	Cancelled       bool       `json:"cancelled"`
	DailyPriceCents int        `json:"daily_price_cents"`
	Currency        string     `json:"currency"`
}
type app struct {
	db          *sql.DB
	tel         *telemetry.Service
	client      *http.Client
	providerURL string
	queue       *paymentqueue.Queue
	producer    *kafka.Writer
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tel, err := telemetry.New(ctx, env("OTEL_SERVICE_NAME", "payments"))
	if err != nil {
		panic("telemetry initialization failed")
	}
	defer tel.Shutdown(context.Background())
	databaseURL := env("DATABASE_URL", "postgres://payments:payments@payments-db:5432/payments?sslmode=disable")
	tel.ConfigurePostgres(databaseURL)
	db, err := sql.Open("postgres", databaseURL)
	if err != nil {
		panic("database initialization failed")
	}
	defer db.Close()
	if err = db.PingContext(ctx); err != nil {
		panic("payments database unavailable")
	}
	_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS store_orders (id UUID PRIMARY KEY, user_id UUID NOT NULL, idempotency_key UUID NOT NULL, fingerprint TEXT NOT NULL, status TEXT NOT NULL, total_cents INTEGER NOT NULL, items JSONB NOT NULL, premium_expires_at TIMESTAMPTZ, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), UNIQUE(user_id,idempotency_key));
 CREATE TABLE IF NOT EXISTS store_subscriptions (user_id UUID PRIMARY KEY, expires_at TIMESTAMPTZ NOT NULL, next_billing_at TIMESTAMPTZ, cancelled BOOLEAN NOT NULL DEFAULT FALSE);`)
	if err != nil {
		panic("payments schema initialization failed")
	}
	port := env("PORT", "8083")
	a := &app{db: db, tel: tel, client: tel.Client(), providerURL: env("MOCK_PROVIDER_URL", "http://mock-stripe:8084/mock-stripe")}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS checkout_results (user_id UUID NOT NULL, idempotency_key UUID NOT NULL, http_status INTEGER NOT NULL, response JSONB NOT NULL, PRIMARY KEY(user_id, idempotency_key))`); err != nil {
		panic("checkout results initialization failed")
	}
	if _, err := db.ExecContext(ctx, `ALTER TABLE checkout_results ADD COLUMN IF NOT EXISTS fingerprint TEXT NOT NULL DEFAULT ''`); err != nil {
		panic("checkout results migration failed")
	}
	if queueURL := os.Getenv("PAYMENTS_QUEUE_URL"); queueURL != "" {
		a.queue, err = paymentqueue.New(ctx, queueURL)
		if err != nil {
			panic("payment FIFO queue initialization failed")
		}
	}
	if os.Getenv("PAYMENTS_DEMO_ENABLED") == "true" && a.queue == nil {
		a.producer = &kafka.Writer{Addr: kafka.TCP(env("KAFKA_BROKER", "kafka:9092")), Topic: env("PAYMENTS_TOPIC", "payment-requests"), Balancer: &kafka.Hash{}, RequiredAcks: kafka.RequireAll}
		defer a.producer.Close()
	}
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", tel.HTTP("GET /healthz", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if db.PingContext(r.Context()) != nil {
			httpx.Error(w, 503, "database unavailable")
			return
		}
		httpx.JSON(w, 200, map[string]string{"status": "ok"})
	})))
	mux.Handle("GET /v1/store/products", tel.HTTP("GET /v1/store/products", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { httpx.JSON(w, 200, map[string]any{"products": catalog}) })))
	mux.Handle("POST /v1/store/checkout", a.safeHTTP("POST /v1/store/checkout", http.HandlerFunc(a.checkout)))
	mux.Handle("GET /v1/store/checkout/status", a.safeHTTP("GET /v1/store/checkout/status", http.HandlerFunc(a.checkoutStatus)))
	mux.Handle("GET /v1/store/orders", a.safeHTTP("GET /v1/store/orders", http.HandlerFunc(a.orders)))
	mux.Handle("GET /v1/store/premium", a.safeHTTP("GET /v1/store/premium", http.HandlerFunc(a.getPremium)))
	mux.Handle("POST /v1/store/premium/cancel", a.safeHTTP("POST /v1/store/premium/cancel", http.HandlerFunc(a.cancel)))
	if os.Getenv("PAYMENTS_DEMO_ENABLED") == "true" {
		demo := &paymentdemo.Simulation{}
		mux.HandleFunc("GET /v1/store/checkout/demo", func(w http.ResponseWriter, r *http.Request) {
			httpx.JSON(w, http.StatusOK, demo.Status(time.Now()))
		})
		mux.HandleFunc("POST /v1/store/checkout/demo", demo.ChangeMode)
		done := make(chan struct{})
		go func() { defer close(done); runSimulation(demo, ctx, a) }()
		defer func() { <-done }()
	}
	server := &http.Server{Addr: ":" + port, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go a.renewLoop(ctx)
	if a.queue != nil {
		go a.consumeSQS(ctx)
	} else {
		go a.consumePayments(ctx, env("KAFKA_BROKER", "kafka:9092"), env("PAYMENTS_TOPIC", "payment-requests"))
	}
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			tel.Log(ctx, slog.LevelError, "payments server stopped")
			stop()
		}
	}()
	<-ctx.Done()
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
}

func (a *app) safeHTTP(operation string, handler http.Handler) http.Handler {
	wrapped := a.tel.HTTP(operation, handler)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clone := r.Clone(r.Context())
		u := *r.URL
		u.RawQuery = ""
		clone.URL = &u
		clone.RequestURI = u.EscapedPath()
		wrapped.ServeHTTP(w, clone)
	})
}

func validate(input *checkoutInput) (int, error) {
	if _, err := uuid.Parse(input.UserID); err != nil {
		return 0, errors.New("invalid user")
	}
	if _, err := uuid.Parse(input.IdempotencyKey); err != nil {
		return 0, errors.New("invalid idempotency key")
	}
	if input.Simulate == "" {
		input.Simulate = "success"
	}
	if input.Simulate != "success" && input.Simulate != "decline" {
		return 0, errors.New("invalid mock outcome")
	}
	if len(input.Items) == 0 || len(input.Items) > 20 {
		return 0, errors.New("invalid cart")
	}
	total := 0
	seen := map[string]bool{}
	for _, it := range input.Items {
		if seen[it.ProductID] || it.Quantity < 1 || it.Quantity > 30 {
			return 0, errors.New("invalid cart item")
		}
		seen[it.ProductID] = true
		found := false
		for _, p := range catalog {
			if p.ID == it.ProductID {
				if p.Kind == "subscription" && it.Quantity != 1 {
					return 0, errors.New("subscription quantity must be one")
				}
				total += p.PriceCents * it.Quantity
				found = true
				break
			}
		}
		if !found {
			return 0, errors.New("unknown product")
		}
	}
	return total, nil
}

func (a *app) charge(ctx context.Context, simulate string) (bool, error) {
	b, _ := json.Marshal(map[string]string{"simulate": simulate})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.providerURL, bytes.NewReader(b))
	if err != nil {
		return false, errors.New("mock provider unavailable")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return false, errors.New("mock provider unavailable")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode == 402 {
		return false, nil
	}
	if resp.StatusCode != 200 {
		return false, errors.New("mock provider unavailable")
	}
	return true, nil
}
func (a *app) checkout(w http.ResponseWriter, r *http.Request) {
	ctx, dbSpan := a.tel.StartDatabaseSpan(r.Context(), "payments", "payments.checkout")
	defer dbSpan.End()
	r = r.WithContext(ctx)
	var input checkoutInput
	if httpx.Decode(r, &input) != nil {
		httpx.Error(w, 400, "invalid checkout request")
		return
	}
	total, err := validate(&input)
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	data, _ := json.Marshal(input)
	hash := sha256.Sum256(data)
	fingerprint := hex.EncodeToString(hash[:])
	tx, err := a.db.BeginTx(r.Context(), nil)
	if err != nil {
		httpx.Error(w, 500, "checkout unavailable")
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(r.Context(), `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, input.UserID); err != nil {
		httpx.Error(w, 500, "checkout unavailable")
		return
	}
	var prevHash string
	var existing order
	var raw []byte
	var expires sql.NullTime
	err = tx.QueryRowContext(r.Context(), `SELECT id,status,total_cents,items,created_at,premium_expires_at,fingerprint FROM store_orders WHERE user_id=$1 AND idempotency_key=$2`, input.UserID, input.IdempotencyKey).Scan(&existing.ID, &existing.Status, &existing.TotalCents, &raw, &existing.CreatedAt, &expires, &prevHash)
	if err == nil {
		if prevHash != fingerprint {
			httpx.Error(w, 409, "idempotency key reused with different request")
			return
		}
		_ = json.Unmarshal(raw, &existing.Items)
		existing.Currency = "USD"
		response := map[string]any{"order": existing}
		if expires.Valid {
			response["premium_expires_at"] = expires.Time
		}
		code := 201
		if existing.Status == "declined" {
			code = 402
		}
		httpx.JSON(w, code, response)
		return
	}
	if err != sql.ErrNoRows {
		httpx.Error(w, 500, "checkout unavailable")
		return
	}
	hasPremium := false
	for _, i := range input.Items {
		if i.ProductID == "premium-day" {
			hasPremium = true
		}
	}
	if hasPremium {
		var active bool
		e := tx.QueryRowContext(r.Context(), `SELECT next_billing_at IS NOT NULL AND NOT cancelled FROM store_subscriptions WHERE user_id=$1`, input.UserID).Scan(&active)
		if e != nil && e != sql.ErrNoRows {
			httpx.Error(w, 500, "checkout unavailable")
			return
		}
		if active {
			httpx.Error(w, 409, "premium subscription already active")
			return
		}
	}
	approved, err := a.charge(r.Context(), input.Simulate)
	if err != nil {
		a.tel.Log(r.Context(), slog.LevelError, "mock payment provider unavailable")
		httpx.Error(w, 502, "mock provider unavailable")
		return
	}
	result := order{ID: uuid.NewString(), Status: "succeeded", Currency: "USD", TotalCents: total, Items: input.Items}
	if !approved {
		result.Status = "declined"
	}
	var expiry *time.Time
	if approved && hasPremium {
		var until time.Time
		err = tx.QueryRowContext(r.Context(), `INSERT INTO store_subscriptions(user_id,expires_at,next_billing_at,cancelled) VALUES($1,now()+interval '1 day',now()+interval '1 day',false) ON CONFLICT(user_id) DO UPDATE SET expires_at=GREATEST(store_subscriptions.expires_at,now())+interval '1 day', next_billing_at=GREATEST(store_subscriptions.expires_at,now())+interval '1 day',cancelled=false RETURNING expires_at`, input.UserID).Scan(&until)
		if err != nil {
			httpx.Error(w, 500, "checkout unavailable")
			return
		}
		expiry = &until
	}
	itemsJSON, _ := json.Marshal(input.Items)
	err = tx.QueryRowContext(r.Context(), `INSERT INTO store_orders(id,user_id,idempotency_key,fingerprint,status,total_cents,items,premium_expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING created_at`, result.ID, input.UserID, input.IdempotencyKey, fingerprint, result.Status, total, string(itemsJSON), expiry).Scan(&result.CreatedAt)
	if err != nil || tx.Commit() != nil {
		httpx.Error(w, 500, "checkout unavailable")
		return
	}
	response := map[string]any{"order": result}
	if expiry != nil {
		response["premium_expires_at"] = expiry
	}
	code := 201
	if !approved {
		code = 402
	}
	httpx.JSON(w, code, response)
}

func (a *app) orders(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartDatabaseSpan(r.Context(), "payments", "payments.orders.list")
	defer span.End()
	r = r.WithContext(ctx)
	id := r.Header.Get("X-Demo-User-ID")
	if _, err := uuid.Parse(id); err != nil {
		httpx.Error(w, 400, "invalid user")
		return
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT id,status,total_cents,items,created_at FROM store_orders WHERE user_id=$1 ORDER BY created_at DESC LIMIT 100`, id)
	if err != nil {
		httpx.Error(w, 500, "orders unavailable")
		return
	}
	defer rows.Close()
	orders := []order{}
	for rows.Next() {
		var o order
		var raw []byte
		if rows.Scan(&o.ID, &o.Status, &o.TotalCents, &raw, &o.CreatedAt) != nil || json.Unmarshal(raw, &o.Items) != nil {
			httpx.Error(w, 500, "orders unavailable")
			return
		}
		o.Currency = "USD"
		orders = append(orders, o)
	}
	if rows.Err() != nil {
		httpx.Error(w, 500, "orders unavailable")
		return
	}
	httpx.JSON(w, 200, map[string]any{"orders": orders})
}
func (a *app) premiumStatus(ctx context.Context, id string) (premium, error) {
	p := premium{DailyPriceCents: 100, Currency: "USD"}
	var expires time.Time
	var next sql.NullTime
	err := a.db.QueryRowContext(ctx, `SELECT expires_at,next_billing_at,cancelled FROM store_subscriptions WHERE user_id=$1`, id).Scan(&expires, &next, &p.Cancelled)
	if err == sql.ErrNoRows {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	p.ExpiresAt = &expires
	p.Active = expires.After(time.Now())
	if next.Valid {
		p.NextBillingAt = &next.Time
	}
	return p, nil
}
func (a *app) getPremium(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartDatabaseSpan(r.Context(), "payments", "payments.premium.get")
	defer span.End()
	r = r.WithContext(ctx)
	id := r.Header.Get("X-Demo-User-ID")
	if _, err := uuid.Parse(id); err != nil {
		httpx.Error(w, 400, "invalid user")
		return
	}
	p, err := a.premiumStatus(r.Context(), id)
	if err != nil {
		httpx.Error(w, 500, "premium unavailable")
		return
	}
	httpx.JSON(w, 200, p)
}
func (a *app) cancel(w http.ResponseWriter, r *http.Request) {
	ctx, span := a.tel.StartDatabaseSpan(r.Context(), "payments", "payments.premium.cancel")
	defer span.End()
	r = r.WithContext(ctx)
	var input struct {
		UserID string `json:"user_id"`
	}
	if httpx.Decode(r, &input) != nil {
		httpx.Error(w, 400, "invalid request")
		return
	}
	if _, err := uuid.Parse(input.UserID); err != nil {
		httpx.Error(w, 400, "invalid user")
		return
	}
	if _, err := a.db.ExecContext(r.Context(), `UPDATE store_subscriptions SET cancelled=true,next_billing_at=NULL WHERE user_id=$1`, input.UserID); err != nil {
		httpx.Error(w, 500, "cancellation unavailable")
		return
	}
	p, err := a.premiumStatus(r.Context(), input.UserID)
	if err != nil {
		httpx.Error(w, 500, "premium unavailable")
		return
	}
	httpx.JSON(w, 200, p)
}

func (a *app) renewLoop(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		if err := a.renewDue(ctx); err != nil && ctx.Err() == nil {
			a.tel.Log(ctx, slog.LevelError, "mock renewal failed; retrying")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (a *app) renewDue(ctx context.Context) error {
	for i := 0; i < 100; i++ {
		done, err := a.renewOne(ctx)
		if err != nil || !done {
			return err
		}
	}
	return nil
}
func (a *app) renewOne(ctx context.Context) (bool, error) {
	ctx, span := a.tel.StartDatabaseSpan(ctx, "payments", "payments.premium.renew")
	defer span.End()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var id string
	var due time.Time
	err = tx.QueryRowContext(ctx, `SELECT user_id,next_billing_at FROM store_subscriptions WHERE NOT cancelled AND next_billing_at<=now() ORDER BY next_billing_at FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id, &due)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	approved, err := a.charge(ctx, "success")
	if err != nil || !approved {
		return false, errors.New("mock renewal failed")
	}
	// Advance from the due date, not wall time, so missed simulated days are processed.
	_, err = tx.ExecContext(ctx, `UPDATE store_subscriptions SET expires_at=$2::timestamptz+interval '1 day',next_billing_at=$2::timestamptz+interval '1 day' WHERE user_id=$1`, id, due)
	if err != nil {
		return false, err
	}
	items, _ := json.Marshal([]item{{ProductID: "premium-day", Quantity: 1}})
	_, err = tx.ExecContext(ctx, `INSERT INTO store_orders(id,user_id,idempotency_key,fingerprint,status,total_cents,items,premium_expires_at) VALUES($1,$2,$3,$4,'succeeded',100,$5,$6::timestamptz+interval '1 day')`, uuid.NewString(), id, uuid.NewString(), "renewal", string(items), due)
	if err != nil {
		return false, err
	}
	return true, tx.Commit()
}
