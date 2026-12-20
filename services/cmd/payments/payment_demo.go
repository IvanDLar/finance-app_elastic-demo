package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const billingCountryMappingError = "billing_country_mapping_error"

type rehearsalCheckoutRequest struct {
	checkoutInput
	BillingCountry string `json:"billing_country"`
}

type rehearsalPayment struct {
	billingCountry string
	providerMode   string
}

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
	var input rehearsalCheckoutRequest
	if markers != 1 || string(msg.Key) != paymentdemo.UserID ||
		json.Unmarshal(msg.Value, &input) != nil || input.UserID != paymentdemo.UserID {
		a.recordCheckoutRehearsal(ctx, "invalid_rehearsal_message")
		return true
	}
	if _, err := validate(&input.checkoutInput); err != nil {
		a.recordCheckoutRehearsal(ctx, "invalid_rehearsal_message")
		return true
	}
	var useFaultyMapping bool
	switch mode {
	case paymentdemo.BrowserCheckout:
		if a.demo == nil {
			a.recordCheckoutRehearsal(ctx, "invalid_rehearsal_message")
			return true
		}
		running, fail := a.demo.NextCheckout(time.Now())
		if !running {
			return true
		}
		useFaultyMapping = fail
	case paymentdemo.Healthy:
	case paymentdemo.MappingRegression, paymentdemo.LegacyRejection, paymentdemo.LegacyProviderFailure, paymentdemo.LegacyTimeout:
		useFaultyMapping = true
	default:
		a.recordCheckoutRehearsal(ctx, "invalid_rehearsal_message")
		return true
	}
	payment, err := a.mapRehearsalPayment(ctx, input, useFaultyMapping)
	if err != nil {
		return true
	}
	span.SetAttributes(attribute.String("coinleaf.payment.billing_country", payment.billingCountry))

	chargeCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	approved, err := a.charge(chargeCtx, payment.providerMode)
	if err != nil || !approved {
		a.recordCheckoutRehearsal(ctx, "mock_provider_failure")
	} else {
		a.recordCheckoutRehearsal(ctx, "")
	}
	return true
}

func (a *app) mapRehearsalPayment(ctx context.Context, input rehearsalCheckoutRequest, useFaultyMapping bool) (rehearsalPayment, error) {
	_, span := a.tel.StartSpan(ctx, "payments.map_request")
	defer span.End()

	country := input.BillingCountry
	if country == "" {
		// Synthetic messages produced before billing_country was added represent US checkouts.
		country = paymentdemo.BillingCountryUS
	}
	if useFaultyMapping && country == paymentdemo.BillingCountryUS {
		span.SetAttributes(
			attribute.String("coinleaf.payment.billing_country", country),
			attribute.String("coinleaf.payment.mapped_billing_country", "USA"),
		)
		country = "USA"
	}

	switch country {
	case paymentdemo.BillingCountryUS, "CA":
		return rehearsalPayment{billingCountry: country, providerMode: input.Simulate}, nil
	default:
		err := errors.New("cannot map billing country to a supported two-letter payment country")
		stack := string(debug.Stack())
		span.RecordError(err, trace.WithAttributes(attribute.String("exception.stacktrace", stack)))
		span.SetStatus(codes.Error, err.Error())
		span.SetAttributes(attribute.String("error.type", billingCountryMappingError))
		a.recordCheckoutRehearsal(ctx, billingCountryMappingError,
			"exception.type", billingCountryMappingError,
			"exception.message", err.Error(),
			"exception.stacktrace", stack)
		return rehearsalPayment{}, err
	}
}

func (a *app) recordCheckoutRehearsal(ctx context.Context, reason string, details ...any) {
	span := trace.SpanFromContext(ctx)
	if reason != "" {
		span.SetStatus(codes.Error, reason)
		span.SetAttributes(attribute.String("error.type", reason))
		fields := []any{"operation", "payments.checkout.rehearsal", "outcome", "failure", "reason", reason}
		a.tel.Log(ctx, slog.LevelError, "checkout processing failed", append(fields, details...)...)
		return
	}
	span.SetStatus(codes.Ok, "")
	a.tel.Log(ctx, slog.LevelInfo, "checkout completed",
		"operation", "payments.checkout.rehearsal", "outcome", "success")
}
