package telemetry

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

func sqsAttributes(name, operation string) []attribute.KeyValue {
	return []attribute.KeyValue{
		attribute.String("messaging.system", "aws_sqs"),
		attribute.String("messaging.system.name", "aws_sqs"),
		attribute.String("messaging.destination.name", name),
		attribute.String("messaging.operation.name", operation),
		attribute.String("messaging.operation.type", operation),
	}
}

func (s *Service) StartSQSProducerSpan(ctx context.Context, name string) (context.Context, trace.Span) {
	return s.Tracer.Start(ctx, "payments.enqueue", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(sqsAttributes(name, "send")...))
}

func (s *Service) StartSQSConsumerSpan(ctx context.Context, name string) (context.Context, trace.Span) {
	attrs := append(sqsAttributes(name, "process"), attribute.String("type", "request"))
	return s.Tracer.Start(ctx, "payments.process", trace.WithSpanKind(trace.SpanKindConsumer), trace.WithAttributes(attrs...))
}
