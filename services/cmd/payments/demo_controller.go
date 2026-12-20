package main

import (
	"net/http"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
)

func registerDemoRoutes(mux *http.ServeMux, tel *telemetry.Service, demo *paymentdemo.Simulation) {
	const get = "GET /v1/store/checkout/demo"
	const post = "POST /v1/store/checkout/demo"
	mux.Handle(get, tel.HTTPWithoutQuery(get, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status := demo.Status(time.Now())
		status.BrowserCheckout = true
		httpx.JSON(w, http.StatusOK, status)
	})))
	mux.Handle(post, tel.HTTPWithoutQuery(post, http.HandlerFunc(demo.ChangeBrowserMode)))
}
