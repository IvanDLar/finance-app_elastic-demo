package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

func (a *app) checkoutStatus(w http.ResponseWriter, r *http.Request) {
	id, key := r.Header.Get("X-Demo-User-ID"), r.Header.Get("X-Idempotency-Key")
	if _, err := uuid.Parse(id); err != nil {
		httpx.Error(w, 400, "invalid user")
		return
	}
	if _, err := uuid.Parse(key); err != nil {
		httpx.Error(w, 400, "invalid idempotency key")
		return
	}
	var status int
	var response []byte
	var fingerprint string
	err := a.db.QueryRowContext(r.Context(), `SELECT http_status,response,fingerprint FROM checkout_results WHERE user_id=$1 AND idempotency_key=$2`, id, key).Scan(&status, &response, &fingerprint)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			httpx.JSON(w, 202, map[string]string{"status": "pending"})
			return
		}
		httpx.Error(w, 500, "status unavailable")
		return
	}
	if fingerprint != r.Header.Get("X-Request-Fingerprint") {
		httpx.Error(w, 409, "idempotency key reused with different request")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(response)
}

func (a *app) consumePayments(ctx context.Context, broker, topic string) {
	const group = "payments-v1"
	reader := kafka.NewReader(kafka.ReaderConfig{Brokers: []string{broker}, Topic: topic, GroupID: group, StartOffset: kafka.FirstOffset, MinBytes: 1, MaxBytes: 1048576})
	defer reader.Close()
	for ctx.Err() == nil {
		msg, err := reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() == nil {
				a.tel.Log(ctx, 8, "payment queue read failed")
			}
			continue
		}
		carrier := propagation.MapCarrier{}
		for _, h := range msg.Headers {
			if h.Key == "traceparent" || h.Key == "tracestate" {
				carrier.Set(h.Key, string(h.Value))
			}
		}
		parent := otel.GetTextMapPropagator().Extract(ctx, carrier)
		processCtx, span := a.tel.StartKafkaConsumerSpan(parent, msg.Topic, broker, group, msg.Partition, msg.Offset)
		processed := a.handleCheckoutRehearsal(processCtx, msg)
		for ctx.Err() == nil {
			if !processed {
				processed = a.processMessage(processCtx, msg.Value) == nil
			}
			if processed {
				if reader.CommitMessages(ctx, msg) == nil {
					break
				}
			}
			a.tel.Log(processCtx, 8, "payment processing failed; retrying")
			select {
			case <-ctx.Done():
				break
			case <-time.After(2 * time.Second):
			}
		}
		span.End()
	}
}

func (a *app) processMessage(ctx context.Context, payload []byte) error {
	var input checkoutInput
	if err := json.Unmarshal(payload, &input); err != nil {
		return nil
	}
	if _, err := uuid.Parse(input.UserID); err != nil {
		return nil
	}
	if _, err := uuid.Parse(input.IdempotencyKey); err != nil {
		return nil
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/store/checkout", bytes.NewReader(payload)).WithContext(ctx)
	result := httptest.NewRecorder()
	a.checkout(result, req)
	if result.Code >= 500 {
		return errorsNewRetry
	}
	fingerprint := sha256.Sum256(payload)
	_, err := a.db.ExecContext(ctx, `INSERT INTO checkout_results(user_id,idempotency_key,http_status,response,fingerprint) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, input.UserID, input.IdempotencyKey, result.Code, result.Body.String(), hex.EncodeToString(fingerprint[:]))
	return err
}

var errorsNewRetry = errors.New("payment processing temporarily unavailable")
