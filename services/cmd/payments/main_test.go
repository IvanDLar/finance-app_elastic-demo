package main

import "testing"

func TestValidateCartAndPrices(t *testing.T) {
	valid := checkoutInput{UserID: "00000000-0000-0000-0000-000000000001", IdempotencyKey: "00000000-0000-0000-0000-000000000002", Items: []item{{ProductID: "premium-day", Quantity: 1}, {ProductID: "theme-pack", Quantity: 2}}}
	total, err := validate(&valid)
	if err != nil || total != 1098 || valid.Simulate != "success" {
		t.Fatalf("unexpected total/outcome: %d %s %v", total, valid.Simulate, err)
	}
	cases := []struct {
		name  string
		items []item
	}{{"unknown", []item{{"invalid", 1}}}, {"zero", []item{{"theme-pack", 0}}}, {"duplicate", []item{{"theme-pack", 1}, {"theme-pack", 1}}}, {"subscription quantity", []item{{"premium-day", 2}}}, {"too many", []item{{"theme-pack", 31}}}}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			input := valid
			input.Items = c.items
			if _, err := validate(&input); err == nil {
				t.Fatal("invalid cart accepted")
			}
		})
	}
}
