package main

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/example/finance-apm-demo/services/internal/httpx"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel/attribute"
)

const (
	topic      = "pricing-demo-quotes"
	quoteRoute = "/v1/pricing/demo/quote"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tel, err := telemetry.New(ctx, "pricing")
	if err != nil {
		log.Fatal(err)
	}
	broker := os.Getenv("KAFKA_BROKER")
	if broker == "" {
		broker = "kafka:9092"
	}
	writer := &kafka.Writer{
		Addr: kafka.TCP(broker), Topic: topic, RequiredAcks: kafka.RequireAll,
		BatchTimeout: 10 * time.Millisecond, MaxAttempts: 1, ReadTimeout: time.Second,
		WriteTimeout: time.Second,
	}
	defer writer.Close()

	demo := &simulation{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/pricing/demo", func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, demo.status(time.Now()))
	})
	mux.HandleFunc("POST /api/pricing/demo", demo.changeMode)
	quote := tel.HTTP("GET "+quoteRoute, quoteHandler(tel, broker, writer.WriteMessages))
	mux.HandleFunc("GET "+quoteRoute, func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !net.ParseIP(host).IsLoopback() {
			http.NotFound(w, r)
			return
		}
		quote.ServeHTTP(w, r)
	})

	server := &http.Server{Addr: ":8085", Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			tel.Log(ctx, slog.LevelError, "pricing server stopped", "error", err.Error())
			stop()
		}
	}()
	demo.run(ctx, tel.Client(), "http://127.0.0.1:8085"+quoteRoute)
	shutdown, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdown)
	_ = tel.Shutdown(shutdown)
}

func quoteHandler(tel *telemetry.Service, broker string, publish func(context.Context, ...kafka.Message) error) http.Handler {
	const body = `{"sku":"demo-quote","price_cents":100,"currency":"USD"}`
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, span := tel.StartKafkaProducerSpan(r.Context(), topic, broker)
		defer span.End()
		span.SetName("pricing.quote.publish")
		if r.Header.Get("X-Pricing-Demo-Fault") == "timeout" {
			span.SetAttributes(attribute.Bool("coinleaf.demo.simulated", true))
			tel.Fail(ctx, span, "simulated pricing Kafka publish timeout", context.DeadlineExceeded)
			httpx.Error(w, http.StatusServiceUnavailable, "simulated pricing publish timeout")
			return
		}
		ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		if err := publish(ctx, kafka.Message{Value: []byte(body)}); err != nil {
			tel.Fail(ctx, span, "pricing Kafka publish failed", err)
			httpx.Error(w, http.StatusServiceUnavailable, "pricing quote unavailable")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	})
}
