package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/example/finance-apm-demo/services/internal/httpx"
)

func TestValidateSharedTransactionFields(t *testing.T) {
	valid := []struct {
		name, amount, currency string
	}{
		{"negative decimal", "-25.4", "mxn"},
		{"maximum numeric", "999999999999.99", "USD"},
		{"leading decimal", ".50", "EUR"},
	}
	for _, test := range valid {
		t.Run(test.name, func(t *testing.T) {
			fields := sharedTransactionFields{Description: "  Rent ", Amount: test.amount, Currency: test.currency, TransactionDate: "2026-12-14"}
			got, err := validateSharedTransaction(&fields, "00000000-0000-0000-0000-000000000001")
			if err != nil {
				t.Fatalf("validate: %v", err)
			}
			if got.Description != "Rent" || got.Amount == "" || got.Category != "general" {
				t.Fatalf("unexpected normalized transaction: %+v", got)
			}
		})
	}
}

func TestValidateSharedTransactionRejectsInvalidValues(t *testing.T) {
	for _, test := range []struct{ name, amount, currency, date string }{
		{"zero", "0.00", "USD", "2026-12-14"},
		{"nonfinite", "NaN", "USD", "2026-12-14"},
		{"extra precision", "1.230", "USD", "2026-12-14"},
		{"overflow", "1000000000000.00", "USD", "2026-12-14"},
		{"bad currency", "1.00", "US", "2026-12-14"},
		{"bad date", "1.00", "USD", "2026-02-30"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fields := sharedTransactionFields{Description: "Bill", Amount: test.amount, Currency: test.currency, TransactionDate: test.date}
			if _, err := validateSharedTransaction(&fields, "00000000-0000-0000-0000-000000000001"); err == nil {
				t.Fatal("expected validation failure")
			}
		})
	}
}

func TestSharedTransactionRequestFingerprintIgnoresGeneratedDate(t *testing.T) {
	first := validatedSharedTransaction{Description: "Coffee", Amount: "4.50", Currency: "USD", Category: "general", TransactionDate: "2026-12-14"}
	second := first
	second.TransactionDate = "2026-12-15"
	spaceID := "00000000-0000-0000-0000-000000000002"
	if sharedTransactionPayloadHash(spaceID, "", first) != sharedTransactionPayloadHash(spaceID, "", second) {
		t.Fatal("omitted date should have a stable retry fingerprint")
	}
	if sharedTransactionPayloadHash(spaceID, "2026-12-14", first) == sharedTransactionPayloadHash(spaceID, "2026-12-15", first) {
		t.Fatal("an explicit date change should change the request fingerprint")
	}
}

func TestSharedRequestFingerprintsIncludePayloadAndTarget(t *testing.T) {
	fields := sharedTransactionFields{Description: "Coffee", Amount: "-004.5", Currency: "usd", TransactionDate: "2026-12-14"}
	first, err := validateSharedTransaction(&fields, "00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	fields.Amount = "-4.50"
	second, err := validateSharedTransaction(&fields, "00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	hash := sharedTransactionPayloadHash("space-a", fields.TransactionDate, first)
	if hash != sharedTransactionPayloadHash("space-a", fields.TransactionDate, second) {
		t.Fatal("equivalent amounts should have the same fingerprint")
	}
	second.Description = "Tea"
	if hash == sharedTransactionPayloadHash("space-a", fields.TransactionDate, second) || hash == sharedTransactionPayloadHash("space-b", fields.TransactionDate, first) {
		t.Fatal("changing the payload or space must change the fingerprint")
	}
	if sharedCommentPayloadHash("space-a", "tx-a", "note") == sharedCommentPayloadHash("space-a", "tx-b", "note") || sharedCommentPayloadHash("space-a", "tx-a", "note") == sharedCommentPayloadHash("space-a", "tx-a", "other") {
		t.Fatal("changing the comment target or body must change the fingerprint")
	}
}

func TestSharedTransactionRequestEmbedsOnlyAllowedFields(t *testing.T) {
	request := httptest.NewRequest("POST", "/", strings.NewReader(`{"description":"Coffee","amount":"4.50","currency":"USD","request_id":"00000000-0000-0000-0000-000000000001"}`))
	var input sharedTransactionInput
	if err := httpx.Decode(request, &input); err != nil {
		t.Fatalf("decode shared transaction: %v", err)
	}
	if input.Description != "Coffee" || input.RequestID == "" {
		t.Fatalf("embedded fields did not decode: %+v", input)
	}
}
