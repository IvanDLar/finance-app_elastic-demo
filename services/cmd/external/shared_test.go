package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/finance-apm-demo/services/internal/telemetry"
)

func TestSharedGateway(t *testing.T) {
	const actor = "00000000-0000-0000-0000-000000000001"
	const invitee = "00000000-0000-0000-0000-000000000002"
	const space = "00000000-0000-0000-0000-000000000003"
	const path = "/shared-spaces/" + space + "/invitations"
	tel, err := telemetry.New(context.Background(), "shared-gateway-test")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = tel.Shutdown(ctx)
	}()

	for _, test := range []struct {
		name, user, body string
		status           int
	}{
		{"invite by trimmed email", actor, `{"email":"  BLAIR@example.test ","request_id":"` + space + `"}`, 201},
		{"self invitation", actor, `{"email":"alex@example.test"}`, 400},
		{"unknown invitee", actor, `{"email":"unknown@example.test"}`, 400},
		{"unknown actor", space, `{"email":"blair@example.test"}`, 400},
		{"missing actor", "", `{"email":"blair@example.test"}`, 400},
		{"forged recipient", actor, `{"invitee_id":"` + invitee + `"}`, 400},
	} {
		t.Run(test.name, func(t *testing.T) {
			moneyCalled := false
			app := &application{usersURL: "http://users", moneyURL: "http://money", tel: tel}
			app.client = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				response := httptest.NewRecorder()
				switch req.URL.String() {
				case "http://users/v1/users":
					response.WriteString(`[{"id":"` + actor + `","email":"alex@example.test"},{"id":"` + invitee + `","email":"blair@example.test"}]`)
				case "http://money/v1" + path:
					moneyCalled = true
					body, _ := io.ReadAll(req.Body)
					var payload map[string]string
					if json.Unmarshal(body, &payload) != nil || len(payload) != 2 || payload["invitee_id"] != invitee || payload["request_id"] != space {
						t.Fatalf("unexpected invitation: %s", body)
					}
					if req.Header.Get(demoActorHeader) != actor || req.Method != "POST" {
						t.Fatal("invalid forwarded user or method")
					}
					response.WriteHeader(201)
				default:
					t.Fatalf("unexpected destination %q", req.URL)
				}
				return response.Result(), nil
			})}
			mux := http.NewServeMux()
			app.registerSharedRoutes(mux)
			request := httptest.NewRequest("POST", "/api"+path+"?user_id=forged", strings.NewReader(test.body))
			request.Header.Set(demoActorHeader, test.user)
			result := httptest.NewRecorder()
			mux.ServeHTTP(result, request)
			if result.Code != test.status || moneyCalled != (test.status == 201) {
				t.Fatalf("got status=%d, money called=%v, body=%s", result.Code, moneyCalled, result.Body)
			}
		})
	}
}
