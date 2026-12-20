package main

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

func registerDemoRoutes(mux *http.ServeMux, tel *telemetry.Service, demo *paymentdemo.Simulation) {
	const get = "GET /v1/store/checkout/demo"
	const post = "POST /v1/store/checkout/demo"
	mux.Handle(get, tel.HTTPWithoutQuery(get, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, demo.Status(time.Now()))
	})))
	mux.Handle(post, tel.HTTPWithoutQuery(post, http.HandlerFunc(demo.ChangeMode)))
}

func runSimulation(s *paymentdemo.Simulation, ctx context.Context, app *app) {
	paymentdemo.Run(ctx, s.NextCheckout, func(ctx context.Context, body []byte, mode string) {
		if err := app.publishRehearsal(ctx, body, mode); err != nil && ctx.Err() == nil {
			app.tel.Log(ctx, slog.LevelError, "synthetic checkout enqueue failed")
		}
	})
}

func (a *app) publishRehearsal(ctx context.Context, body []byte, mode string) error {
	var span trace.Span
	if a.queue != nil {
		ctx, span = a.tel.StartSQSProducerSpan(ctx, a.queue.Name())
	} else {
		ctx, span = a.tel.StartKafkaProducerSpan(ctx, a.producer.Topic, a.producer.Addr.String())
	}
	defer span.End()
	span.SetAttributes(attribute.Bool("coinleaf.demo.simulated", true))
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	msg := kafka.Message{Key: []byte(paymentdemo.UserID), Value: body, Headers: []kafka.Header{{Key: paymentdemo.Header, Value: []byte(mode)}}}
	for _, key := range []string{"traceparent", "tracestate"} {
		if value := carrier.Get(key); value != "" {
			msg.Headers = append(msg.Headers, kafka.Header{Key: key, Value: []byte(value)})
		}
	}
	if a.queue != nil {
		return a.queue.Send(ctx, msg)
	}
	return a.producer.WriteMessages(ctx, msg)
}
