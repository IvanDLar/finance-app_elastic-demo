package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAnalyticsProjectionUsesNumericQuantity(t *testing.T) {
	doc := buildAnalyticsDocument(transaction{ID: "id-1", UserID: "user-1", Description: "Coffee", Payee: "Cafe", Amount: "-12.50", Currency: "USD", Category: "food", TransactionDate: "2026-12-01"})
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"quantity":-12.50`) || !strings.Contains(string(b), `"title":"Coffee"`) || !strings.Contains(string(b), `"payee":"Cafe"`) {
		t.Fatalf("unexpected projection: %s", b)
	}
}

func TestElasticRequestAuthentication(t *testing.T) {
	t.Setenv("ELASTICSEARCH_API_KEY", "test-key")
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "ApiKey test-key" {
			t.Errorf("unexpected authorization header %q", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	status, _, err := elasticRequest(context.Background(), server.Client(), http.MethodGet, server.URL, nil)
	if err != nil || status != http.StatusOK {
		t.Fatalf("HTTPS request: status=%d err=%v", status, err)
	}
	if _, _, err := elasticRequest(context.Background(), http.DefaultClient, http.MethodGet, "http://localhost:9200", nil); err == nil {
		t.Fatal("expected HTTP request with API key to be rejected")
	}
}
