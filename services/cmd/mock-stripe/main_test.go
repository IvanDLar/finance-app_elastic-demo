package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMockProvider(t *testing.T) {
	for _, c := range []struct {
		body   string
		status int
	}{{`{"simulate":"success"}`, 200}, {`{"simulate":"decline"}`, 402}, {`{"simulate":"success","card_number":"4111111111111111"}`, 400}} {
		w := httptest.NewRecorder()
		mockStripe(w, httptest.NewRequest("POST", "/mock-stripe", strings.NewReader(c.body)))
		if w.Code != c.status || strings.Contains(w.Body.String(), "411111") {
			t.Fatalf("status %d, response %q", w.Code, w.Body.String())
		}
	}
}
