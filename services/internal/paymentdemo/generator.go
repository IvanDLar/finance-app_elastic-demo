package paymentdemo

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Run drives the same rehearsal on either the legacy gateway or Payments host.
func Run(ctx context.Context, next func(time.Time) (bool, bool), publish func(context.Context, []byte, string)) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			running, fail := next(time.Now())
			if !running {
				continue
			}
			mode := Healthy
			if fail {
				mode = MappingRegression
			}
			body, _ := json.Marshal(struct {
				UserID string `json:"user_id"`
				Items  []struct {
					ProductID string `json:"product_id"`
					Quantity  int    `json:"quantity"`
				} `json:"items"`
				IdempotencyKey string `json:"idempotency_key"`
				Simulate       string `json:"simulate"`
				BillingCountry string `json:"billing_country"`
			}{UserID: UserID, Items: []struct {
				ProductID string `json:"product_id"`
				Quantity  int    `json:"quantity"`
			}{{ProductID: "theme-pack", Quantity: 1}}, IdempotencyKey: uuid.NewString(), Simulate: "success", BillingCountry: BillingCountryUS})
			publish(ctx, body, mode)
		}
	}
}
