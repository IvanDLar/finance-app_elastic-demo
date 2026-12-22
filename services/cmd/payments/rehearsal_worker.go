package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

func (a *app) consumeRehearsal(ctx context.Context) {
	broker := env("KAFKA_BROKER", "kafka:9092")
	topic := env("PAYMENTS_TOPIC", "coinleaf-payments-rehearsal")
	group := env("PAYMENTS_GROUP", "coinleaf-rehearsal-workers")
	pacing, err := time.ParseDuration(env("REHEARSAL_PROCESS_INTERVAL", "350ms"))
	if err != nil || pacing < 0 {
		panic("invalid rehearsal process interval")
	}
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers: []string{broker}, Topic: topic, GroupID: group,
		StartOffset: kafka.FirstOffset, MinBytes: 1, MaxBytes: 1024 * 1024,
	})
	defer reader.Close()

	for ctx.Err() == nil {
		msg, err := reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() == nil {
				a.tel.Log(ctx, slog.LevelWarn, "rehearsal queue read failed")
			}
			if !waitRehearsal(ctx, time.Second) {
				return
			}
			continue
		}
		if !waitRehearsal(ctx, pacing) {
			return
		}
		carrier := propagation.MapCarrier{}
		for _, header := range msg.Headers {
			carrier.Set(header.Key, string(header.Value))
		}
		parent := otel.GetTextMapPropagator().Extract(ctx, carrier)
		processCtx, span := a.tel.StartKafkaConsumerSpan(parent, msg.Topic, broker, group, msg.Partition, msg.Offset)
		if !a.handleCheckoutRehearsal(processCtx, msg) {
			a.recordCheckoutRehearsal(processCtx, "invalid_rehearsal_message")
		}
		span.End()

		// Never fetch the next offset until this one is acknowledged.
		for ctx.Err() == nil {
			commitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := reader.CommitMessages(commitCtx, msg)
			cancel()
			if err == nil {
				break
			}
			if !waitRehearsal(ctx, time.Second) {
				return
			}
		}
	}
}

func waitRehearsal(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}
