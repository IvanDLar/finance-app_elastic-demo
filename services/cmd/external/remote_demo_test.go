package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
)

func TestRemoteDemoSharesControllerAcrossGateways(t *testing.T) {
	t.Setenv("COINLEAF_COGNITO_ISSUER", "https://issuer.example")
	controller := &paymentdemo.Simulation{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/store/checkout/demo" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost {
			controller.ChangeMode(w, r)
			return
		}
		httpx.JSON(w, 200, controller.Status(time.Now()))
	}))
	defer upstream.Close()
	tel, err := telemetry.New(context.Background(), "gateway-test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = tel.Shutdown(ctx)
	}()
	first := &application{paymentsURL: upstream.URL, client: upstream.Client(), tel: tel}
	second := &application{paymentsURL: upstream.URL, client: upstream.Client(), tel: tel}
	post := httptest.NewRequest(http.MethodPost, "/api/store/checkout/demo", strings.NewReader(`{"mode":"severe_degradation"}`))
	response := httptest.NewRecorder()
	first.remoteDemo(response, post)
	if response.Code != 200 {
		t.Fatalf("change returned %d", response.Code)
	}
	response = httptest.NewRecorder()
	second.remoteDemo(response, httptest.NewRequest(http.MethodGet, "/api/store/checkout/demo", nil))
	var status paymentdemo.SimulationStatus
	if response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &status) != nil || status.Mode != paymentdemo.SevereDegradation {
		t.Fatalf("shared status unavailable: %s", response.Body.String())
	}
	response = httptest.NewRecorder()
	first.accountAccessMiddleware(http.HandlerFunc(first.remoteDemo)).ServeHTTP(response,
		httptest.NewRequest(http.MethodGet, "/api/store/checkout/demo", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated request returned %d", response.Code)
	}
}
