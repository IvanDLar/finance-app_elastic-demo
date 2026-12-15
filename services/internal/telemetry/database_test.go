package telemetry

import (
	"context"
	"fmt"
	"strings"
	"testing"

	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestDatabaseSpanIdentifiesDestinationsWithoutCredentials(t *testing.T) {
	for _, tc := range []struct {
		namespace, dsn, name, host, peer string
		port                             int
	}{
		{"users", "postgres://private_user:secret_password@users-db:5432/users?sslmode=disable&token=secret_token", "users", "users-db", "postgresql/users", 5432},
		{"money", "postgres://private_user:secret_password@money-db:6543/ledger", "ledger", "money-db", "postgresql/money", 6543},
		{"payments", "postgres://payments-db/payments", "payments", "payments-db", "postgresql/payments", 5432},
	} {
		t.Run(tc.namespace, func(t *testing.T) {
			exporter := tracetest.NewInMemoryExporter()
			provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
			defer provider.Shutdown(context.Background())
			s := &Service{Tracer: provider.Tracer("test")}
			s.ConfigurePostgres(tc.dsn)
			_, span := s.StartDatabaseSpan(context.Background(), tc.namespace, "query")
			span.End()
			spans := exporter.GetSpans()
			if len(spans) != 1 || spans[0].SpanKind != trace.SpanKindClient {
				t.Fatalf("expected client span, got %+v", spans)
			}
			attrs := map[string]string{}
			for _, a := range spans[0].Attributes {
				attrs[string(a.Key)] = a.Value.Emit()
			}
			for key, want := range map[string]string{"db.system": "postgresql", "db.name": tc.name, "db.namespace": tc.name, "peer.service": tc.peer, "server.address": tc.host, "server.port": fmt.Sprint(tc.port)} {
				if attrs[key] != want {
					t.Errorf("%s: got %q; want %q", key, attrs[key], want)
				}
			}
			if text := fmt.Sprint(attrs); strings.Contains(text, "secret_") || strings.Contains(text, "private_user") {
				t.Fatalf("credentials leaked: %s", text)
			}
		})
	}
}

func TestUnsupportedPostgresDSNFallsBackToLogicalIdentity(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer provider.Shutdown(context.Background())
	s := &Service{Tracer: provider.Tracer("test")}
	s.ConfigurePostgres("host=users-db password=secret_password dbname=users")
	_, span := s.StartDatabaseSpan(context.Background(), "users", "query")
	span.End()
	attrs := fmt.Sprint(exporter.GetSpans()[0].Attributes)
	if strings.Contains(attrs, "secret_password") || !strings.Contains(attrs, "postgresql/users") {
		t.Fatalf("unexpected attributes: %s", attrs)
	}
}
