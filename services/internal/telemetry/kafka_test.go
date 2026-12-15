package telemetry

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/segmentio/kafka-go"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

func TestKafkaSpansIncludeOnlyInfrastructureMetadata(t *testing.T) {
	exporter := tracetest.NewInMemoryExporter()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer provider.Shutdown(context.Background())
	s := &Service{Tracer: provider.Tracer("test")}
	broker := kafka.TCP("kafka:9092").String()
	ctx, producer := s.StartKafkaProducerSpan(context.Background(), "payment-requests", broker)
	_, consumer := s.StartKafkaConsumerSpan(ctx, "payment-requests", broker, "payments-v1", 2, 42)
	consumer.End()
	producer.End()
	spans := exporter.GetSpans()
	if len(spans) != 2 {
		t.Fatalf("expected two spans; got %d", len(spans))
	}
	if spans[0].SpanKind != trace.SpanKindConsumer || spans[1].SpanKind != trace.SpanKindProducer || spans[0].Parent.SpanID() != spans[1].SpanContext.SpanID() {
		t.Fatal("producer/consumer parentage or kind incorrect")
	}
	for _, span := range spans {
		attrs := map[string]string{}
		for _, a := range span.Attributes {
			attrs[string(a.Key)] = a.Value.Emit()
		}
		for key, want := range map[string]string{"messaging.system": "kafka", "messaging.system.name": "kafka", "messaging.destination.name": "payment-requests", "server.address": "kafka", "server.port": "9092"} {
			if attrs[key] != want {
				t.Errorf("%s: %s = %q, want %q", span.Name, key, attrs[key], want)
			}
		}
		for _, forbidden := range []string{"user", "cart", "body", "message.key", "idempotency"} {
			if strings.Contains(strings.ToLower(fmt.Sprint(attrs)), forbidden) {
				t.Fatalf("sensitive attribute in %s: %v", span.Name, attrs)
			}
		}
		if span.SpanKind == trace.SpanKindConsumer && (attrs["messaging.consumer.group.name"] != "payments-v1" || attrs["messaging.destination.partition.id"] != "2" || attrs["messaging.kafka.offset"] != "42") {
			t.Errorf("missing consumer metadata: %v", attrs)
		}
	}
}

func TestKafkaAttributesIgnoreInvalidBroker(t *testing.T) {
	attrs := fmt.Sprint(kafkaAttributes("payment-requests", "not-a-host-port", "send"))
	if strings.Contains(attrs, "server.address") || strings.Contains(attrs, "server.port") {
		t.Fatalf("unexpected invalid broker metadata: %s", attrs)
	}
}
