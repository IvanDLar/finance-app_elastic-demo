package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
)

type storeItem struct {
	ProductID string `json:"product_id"`
	Quantity  int    `json:"quantity"`
}
type checkoutRequest struct {
	UserID         string      `json:"user_id"`
	Items          []storeItem `json:"items"`
	IdempotencyKey string      `json:"idempotency_key"`
	Simulate       string      `json:"simulate,omitempty"`
}
type cancelRequest struct {
	UserID string `json:"user_id"`
}

func (a *application) safeStoreHTTP(operation string, handler http.Handler) http.Handler {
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

func (a *application) storeProducts(w http.ResponseWriter, r *http.Request) {
	a.forward(w, r, "gateway.store.products", http.MethodGet, a.paymentsURL+"/v1/store/products", nil)
}

// Check existence without placing the user ID in an instrumented URL.
func (a *application) storeUserExists(r *http.Request, id string) (bool, error) {
	if _, err := uuid.Parse(id); err != nil {
		return false, nil
	}
	status, payload, err := a.call(r.Context(), http.MethodGet, a.usersURL+"/v1/users", nil)
	if err != nil || status != http.StatusOK {
		return false, errors.New("users service unavailable")
	}
	var users []struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(payload, &users) != nil {
		return false, errors.New("users service unavailable")
	}
	for _, u := range users {
		if u.ID == id {
			return true, nil
		}
	}
	return false, nil
}
func (a *application) storeCheckout(w http.ResponseWriter, r *http.Request) {
	var input checkoutRequest
	if httpx.Decode(r, &input) != nil {
		httpx.Error(w, 400, "invalid checkout request")
		return
	}
	if _, err := uuid.Parse(input.IdempotencyKey); err != nil {
		httpx.Error(w, 400, "invalid idempotency key")
		return
	}
	userID, err := uuid.Parse(input.UserID)
	if err != nil {
		httpx.Error(w, 400, "invalid user")
		return
	}
	// Canonical UUID bytes ensure alternate spellings of the same user route to the same partition.
	input.UserID = userID.String()
	exists, err := a.storeUserExists(r, input.UserID)
	if err != nil {
		httpx.Error(w, 502, "users service unavailable")
		return
	}
	if !exists {
		httpx.Error(w, 400, "invalid user")
		return
	}
	b, _ := json.Marshal(input)
	fingerprint := sha256.Sum256(b)
	ctx, span := a.tel.StartKafkaProducerSpan(r.Context(), a.producer.Topic, a.producer.Addr.String())
	defer span.End()
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	headers := make([]kafka.Header, 0, 2)
	for _, key := range []string{"traceparent", "tracestate"} {
		if value := carrier.Get(key); value != "" {
			headers = append(headers, kafka.Header{Key: key, Value: []byte(value)})
		}
	}
	publishCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := a.producer.WriteMessages(publishCtx, paymentMessage(input.UserID, b, headers)); err != nil {
		span.SetStatus(codes.Error, "payment queue unavailable")
		a.tel.Log(ctx, 8, "payment queue unavailable")
		httpx.Error(w, http.StatusServiceUnavailable, "payment queue unavailable; retry with the same idempotency key")
		return
	}
	httpx.JSON(w, http.StatusAccepted, map[string]string{"status": "pending", "idempotency_key": input.IdempotencyKey, "fingerprint": hex.EncodeToString(fingerprint[:])})
}

// A stable user key keeps that user's checkout events ordered within one partition.
func paymentMessage(userID string, body []byte, headers []kafka.Header) kafka.Message {
	return kafka.Message{Key: []byte(userID), Value: body, Headers: headers}
}
func (a *application) storeCancel(w http.ResponseWriter, r *http.Request) {
	var input cancelRequest
	if httpx.Decode(r, &input) != nil {
		httpx.Error(w, 400, "invalid cancellation request")
		return
	}
	exists, err := a.storeUserExists(r, input.UserID)
	if err != nil {
		httpx.Error(w, 502, "users service unavailable")
		return
	}
	if !exists {
		httpx.Error(w, 400, "invalid cancellation request")
		return
	}
	b, _ := json.Marshal(input)
	a.forward(w, r, "gateway.store.cancel", http.MethodPost, a.paymentsURL+"/v1/store/premium/cancel", b)
}

// Strip query parameters before otelhttp sees the request, then pass the user
// identifier in a header to the downstream service. Neither is recorded in spans.
func (a *application) safeStoreQuery(operation, path string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("user_id")
		key := r.URL.Query().Get("idempotency_key")
		fingerprint := r.URL.Query().Get("fingerprint")
		clone := r.Clone(r.Context())
		u := *r.URL
		u.RawQuery = ""
		clone.URL = &u
		clone.RequestURI = u.EscapedPath()
		a.tel.HTTP(operation, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, err := uuid.Parse(id); err != nil {
				httpx.Error(w, 400, "invalid user")
				return
			}
			req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, a.paymentsURL+path, nil)
			if err != nil {
				httpx.Error(w, 502, "payments service unavailable")
				return
			}
			req.Header.Set("X-Demo-User-ID", id)
			if path == "/v1/store/checkout/status" {
				if _, err := uuid.Parse(key); err != nil {
					httpx.Error(w, 400, "invalid idempotency key")
					return
				}
				req.Header.Set("X-Idempotency-Key", key)
				req.Header.Set("X-Request-Fingerprint", fingerprint)
			}
			resp, err := a.client.Do(req)
			if err != nil {
				httpx.Error(w, 502, "payments service unavailable")
				return
			}
			defer resp.Body.Close()
			payload, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			if err != nil {
				httpx.Error(w, 502, "payments service unavailable")
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(resp.StatusCode)
			_, _ = io.Copy(w, bytes.NewReader(payload))
		})).ServeHTTP(w, clone)
	})
}
