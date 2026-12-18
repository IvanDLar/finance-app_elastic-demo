package telemetry

import (
	"context"
	"net"
	"strconv"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// kafkaAttributes only accepts infrastructure metadata, never a Kafka key,
// message body, user ID, cart, or arbitrary headers. Both system attributes are
// included for compatibility with older Elastic intake and newer OTel schemas.
func kafkaAttributes(topic, broker, operation string) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		attribute.String("messaging.system", "kafka"),
		attribute.String("messaging.system.name", "kafka"),
		attribute.String("messaging.destination.name", topic),
		attribute.String("messaging.destination", topic),
		attribute.String("messaging.operation.name", operation),
		attribute.String("messaging.operation.type", operation),
	}
	if host, port, err := net.SplitHostPort(broker); err == nil && host != "" {
		attrs = append(attrs, attribute.String("server.address", host))
		if n, err := strconv.Atoi(port); err == nil && n > 0 && n <= 65535 {
			attrs = append(attrs, attribute.Int("server.port", n))
		}
	}
	return attrs
}

// StartKafkaProducerSpan instruments one send without capturing message data.
func (s *Service) StartKafkaProducerSpan(ctx context.Context, topic, broker string) (context.Context, trace.Span) {
	return s.Tracer.Start(ctx, "payments.enqueue", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(kafkaAttributes(topic, broker, "send")...))
}

// StartKafkaConsumerSpan instruments processing using broker-assigned metadata.
func (s *Service) StartKafkaConsumerSpan(ctx context.Context, topic, broker, group string, partition int, offset int64) (context.Context, trace.Span) {
	attrs := kafkaAttributes(topic, broker, "process")
	attrs = append(attrs,
		// Treat checkout processing as an application request in Elastic's
		// inventory while keeping the Kafka consumer kind and attributes.
		attribute.String("type", "request"),
		attribute.String("messaging.consumer.group.name", group),
		attribute.String("messaging.kafka.consumer.group", group),
		attribute.String("messaging.destination.partition.id", strconv.Itoa(partition)),
		attribute.Int64("messaging.kafka.offset", offset),
	)
	return s.Tracer.Start(ctx, "payments.process", trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(attrs...))
}
