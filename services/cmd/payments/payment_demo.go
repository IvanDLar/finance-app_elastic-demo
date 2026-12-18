package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"

	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// handleCheckoutRehearsal recognizes broker-only demo messages before normal
// checkout can write an order, update a subscription, or save a result.
func (a *app) handleCheckoutRehearsal(ctx context.Context, msg kafka.Message) bool {
	var mode string
	var markers int
	for _, header := range msg.Headers {
		if header.Key == paymentdemo.Header {
			markers++
			mode = string(header.Value)
		}
	}
	if markers == 0 && string(msg.Key) != paymentdemo.UserID {
		return false
	}
	span := trace.SpanFromContext(ctx)
	span.SetAttributes(attribute.Bool("coinleaf.demo.simulated", true))
	var input checkoutInput
	if markers != 1 || string(msg.Key) != paymentdemo.UserID ||
		json.Unmarshal(msg.Value, &input) != nil || input.UserID != paymentdemo.UserID {
		a.recordCheckoutRehearsal(ctx, "invalid_rehearsal_message")
		return true
	}
	if _, err := validate(&input); err != nil {
		a.recordCheckoutRehearsal(ctx, "invalid_rehearsal_message")
		return true
	}
	var reject bool
	switch mode {
	case paymentdemo.Healthy:
	case paymentdemo.Rejection, paymentdemo.LegacyProviderFailure, paymentdemo.LegacyTimeout:
		reject = true
	default:
		a.recordCheckoutRehearsal(ctx, "invalid_rehearsal_message")
		return true
	}
	chargeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	approved, err := a.charge(chargeCtx, input.Simulate)
	switch {
	case err != nil || !approved:
		a.recordCheckoutRehearsal(ctx, "mock_provider_failure")
	case reject:
		a.recordCheckoutRehearsal(ctx, "simulated_payment_rejection")
	default:
		a.recordCheckoutRehearsal(ctx, "")
	}
	return true
}

func (a *app) recordCheckoutRehearsal(ctx context.Context, reason string) {
	span := trace.SpanFromContext(ctx)
	if reason != "" {
		span.SetStatus(codes.Error, reason)
		span.SetAttributes(attribute.String("error.type", reason))
		a.tel.Log(ctx, slog.LevelError, "synthetic checkout failed",
			"operation", "payments.checkout.rehearsal", "outcome", "failure", "reason", reason)
		return
	}
	span.SetStatus(codes.Ok, "")
	a.tel.Log(ctx, slog.LevelInfo, "synthetic checkout completed",
		"operation", "payments.checkout.rehearsal", "outcome", "success")
}
