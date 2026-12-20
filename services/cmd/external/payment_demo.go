package main

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
)

// The gateway's account middleware authenticates requests before forwarding them
// to the single Payments controller on the private network.
func (a *application) remoteDemo(w http.ResponseWriter, r *http.Request) {
	var body []byte
	if r.Method == http.MethodPost {
		var input struct {
			Mode string `json:"mode"`
		}
		if err := httpx.Decode(r, &input); err != nil {
			httpx.Error(w, http.StatusBadRequest, "invalid demo mode")
			return
		}
		body, _ = json.Marshal(input)
	}
	a.forward(w, r, "gateway.store.checkout.demo", r.Method, a.paymentsURL+"/v1/store/checkout/demo", body)
}

func runSimulation(s *paymentdemo.Simulation, ctx context.Context, app *application) {
	paymentdemo.Run(ctx, s.NextCheckout, func(ctx context.Context, body []byte, mode string) {
		_ = app.publishPayment(ctx, paymentdemo.UserID, body, mode)
	})
}
