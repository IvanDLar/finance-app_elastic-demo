package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/paymentqueue"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
)

type checkoutQueueRecorder struct {
	paymentqueue.API
	sent []*sqs.SendMessageInput
}

func (r *checkoutQueueRecorder) SendMessage(_ context.Context, input *sqs.SendMessageInput, _ ...func(*sqs.Options)) (*sqs.SendMessageOutput, error) {
	r.sent = append(r.sent, input)
	return &sqs.SendMessageOutput{}, nil
}

func TestBrowserDemoCheckoutUsesSameRouteAndQueueWithoutUsingTheSignedInAccount(t *testing.T) {
	t.Setenv("COINLEAF_COGNITO_ISSUER", "https://issuer.example.test")
	t.Setenv("COINLEAF_ADMIN_EMAIL", "")
	tel, err := telemetry.New(context.Background(), "gateway-checkout-test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = tel.Shutdown(ctx)
	})
	queue := new(checkoutQueueRecorder)
	app := &application{demoRemote: true, tel: tel, usersURL: "http://users",
		queue: &paymentqueue.Queue{URL: "https://example.test/payments.fifo", Client: queue},
		client: &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.URL.Path != "/v1/account/resolve" {
				t.Fatalf("demo checkout unexpectedly looked up a real purchaser: %q", req.URL.Path)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(
				`{"id":"00000000-0000-0000-0000-000000000001","email":"shopper@example.test"}`))}, nil
		})},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/store/checkout", app.storeCheckout)
	handler := app.gatewayHandler(mux)
	body := fmt.Sprintf(`{"user_id":%q,"items":[{"product_id":"theme-pack","quantity":1}],"idempotency_key":"00000000-0000-4000-8000-000000000123","billing_country":"US"}`, paymentdemo.UserID)
	for _, tc := range []struct {
		remote, authenticated bool
		want                  int
	}{
		{true, false, http.StatusUnauthorized},
		{false, true, http.StatusForbidden},
		{true, true, http.StatusAccepted},
	} {
		app.demoRemote = tc.remote
		req := httptest.NewRequest(http.MethodPost, "/api/store/checkout", strings.NewReader(body))
		req.Header.Set("Traceparent", "00-abcdef012345678989abcdef01234567-0123456789abcdef-01")
		if tc.authenticated {
			req.Header.Set("X-Auth-Request-User", "cognito-shopper")
			req.Header.Set("X-Auth-Request-Email", "shopper@example.test")
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != tc.want {
			t.Fatalf("checkout returned %d, want %d: %s", response.Code, tc.want, response.Body.String())
		}
	}
	if len(queue.sent) != 1 {
		t.Fatalf("expected only the authorized demo to reach SQS, got %d sends", len(queue.sent))
	}
	msg := queue.sent[0]
	if aws.ToString(msg.MessageGroupId) != paymentdemo.UserID ||
		aws.ToString(msg.MessageAttributes[paymentdemo.Header].StringValue) != paymentdemo.BrowserCheckout ||
		!strings.HasPrefix(aws.ToString(msg.MessageAttributes["traceparent"].StringValue), "00-abcdef012345678989abcdef01234567-") ||
		!strings.Contains(aws.ToString(msg.MessageBody), `"billing_country":"US"`) {
		t.Fatal("queue message lost the isolated account, billing country or browser trace")
	}
}
