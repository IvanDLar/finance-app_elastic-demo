package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/example/finance-apm-demo/services/internal/paymentqueue"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"github.com/google/uuid"
)

// TestSQSCheckoutRetryAndRedelivery exercises durable checkout against PostgreSQL.
// COINLEAF_TEST_DATABASE_URL must point to a disposable test database.
func TestSQSCheckoutRetryAndRedelivery(t *testing.T) {
	dsn := os.Getenv("COINLEAF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := u.Query()
	query.Set("search_path", schema)
	u.RawQuery = query.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.ExecContext(ctx, `
 CREATE TABLE store_orders (id UUID PRIMARY KEY, user_id UUID NOT NULL, idempotency_key UUID NOT NULL, fingerprint TEXT NOT NULL, status TEXT NOT NULL, total_cents INTEGER NOT NULL, items JSONB NOT NULL, premium_expires_at TIMESTAMPTZ, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), UNIQUE(user_id,idempotency_key));
 CREATE TABLE store_subscriptions (user_id UUID PRIMARY KEY, expires_at TIMESTAMPTZ NOT NULL, next_billing_at TIMESTAMPTZ, cancelled BOOLEAN NOT NULL DEFAULT FALSE);
 CREATE TABLE checkout_results (user_id UUID NOT NULL, idempotency_key UUID NOT NULL, http_status INTEGER NOT NULL, response JSONB NOT NULL, fingerprint TEXT NOT NULL, PRIMARY KEY(user_id,idempotency_key));`)
	if err != nil {
		t.Fatal(err)
	}
	var charges atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if charges.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(200)
	}))
	defer provider.Close()
	t.Setenv("LOG_PATH", t.TempDir()+"/payments.json")
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-protobuf")
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	tel, err := telemetry.New(ctx, "payments")
	if err != nil {
		t.Fatal(err)
	}
	defer tel.Shutdown(context.Background())
	recorder := &deleteRecorder{}
	app := &app{db: db, tel: tel, client: tel.Client(), providerURL: provider.URL, queue: &paymentqueue.Queue{Client: recorder, URL: "queue"}}
	input := checkoutInput{UserID: uuid.NewString(), IdempotencyKey: uuid.NewString(), Items: []item{{ProductID: "theme-pack", Quantity: 1}}}
	body, _ := json.Marshal(input)
	msg := types.Message{Body: aws.String(string(body)), ReceiptHandle: aws.String("receipt"), Attributes: map[string]string{"MessageGroupId": input.UserID}}
	if err := app.processSQS(ctx, msg); err == nil || recorder.deletes != 0 {
		t.Fatal("retryable provider error was acknowledged")
	}
	if err := app.processSQS(ctx, msg); err != nil || recorder.deletes != 1 {
		t.Fatalf("successful processing: %v", err)
	}
	if err := app.processSQS(ctx, msg); err != nil || recorder.deletes != 2 {
		t.Fatalf("redelivery: %v", err)
	}
	if charges.Load() != 2 {
		t.Fatalf("expected one failed and one successful charge, got %d", charges.Load())
	}
	var orders, results int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM store_orders").Scan(&orders); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM checkout_results").Scan(&results); err != nil {
		t.Fatal(err)
	}
	if orders != 1 || results != 1 {
		t.Fatalf("duplicate durable rows: orders=%d results=%d", orders, results)
	}
}
