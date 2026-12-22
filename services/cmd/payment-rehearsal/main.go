package main

import (
	"context"
	"encoding/json"
	"flag"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
	"github.com/google/uuid"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// partitionByShard keeps traffic evenly split without relying on hash collisions.
type partitionByShard struct{}

func (partitionByShard) Balance(message kafka.Message, partitions ...int) int {
	shard, _ := strconv.Atoi(strings.TrimPrefix(string(message.Key), "coinleaf-rehearsal-"))
	return partitions[shard%len(partitions)]
}

func main() {
	count := flag.Int("count", 2400, "number of synthetic checkouts")
	failurePercent := flag.Int("failure-percent", 40, "percentage using the mapping regression")
	flag.Parse()
	if *count < 1 || *count > 12000 || *failurePercent < 0 || *failurePercent > 100 {
		log.Fatal("count must be 1–12000 and failure-percent must be 0–100")
	}
	broker, topic := os.Getenv("KAFKA_BROKER"), os.Getenv("PAYMENTS_TOPIC")
	if broker == "" || topic != "coinleaf-payments-rehearsal" {
		log.Fatal("set KAFKA_BROKER and the isolated coinleaf-payments-rehearsal topic")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tel, err := telemetry.New(ctx, "payment-rehearsal-publisher")
	if err != nil {
		log.Fatal(err)
	}
	defer func() {
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_ = tel.Shutdown(shutdown)
	}()
	if err := publish(ctx, tel, broker, topic, *count, *failurePercent); err != nil {
		log.Print(err)
		// Flush failed producer spans before exiting with failure.
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		_ = tel.Shutdown(shutdown)
		stop()
		os.Exit(1)
	}
	log.Printf("published %d synthetic checkouts", *count)
}

func publish(ctx context.Context, tel *telemetry.Service, broker, topic string, count, failurePercent int) error {
	writer := &kafka.Writer{Addr: kafka.TCP(broker), Topic: topic, Balancer: partitionByShard{}, RequiredAcks: kafka.RequireAll, BatchTimeout: 20 * time.Millisecond}
	defer writer.Close()
	budget := 0
	for i := 0; i < count; {
		messages := make([]kafka.Message, 0, 60)
		spans := make([]trace.Span, 0, cap(messages))
		for len(messages) < cap(messages) && i < count {
			messageCtx, span := tel.StartKafkaProducerSpan(ctx, topic, broker)
			spans = append(spans, span)
			carrier := propagation.MapCarrier{}
			otel.GetTextMapPropagator().Inject(messageCtx, carrier)
			mode := paymentdemo.Healthy
			budget += failurePercent
			if budget >= 100 {
				budget -= 100
				mode = paymentdemo.MappingRegression
			}
			body, _ := json.Marshal(map[string]any{
				"user_id": paymentdemo.UserID, "idempotency_key": uuid.NewString(),
				"simulate": "success", "billing_country": paymentdemo.BillingCountryUS,
				"items": []map[string]any{{"product_id": "theme-pack", "quantity": 1}},
			})
			messages = append(messages, kafka.Message{Key: []byte(paymentdemo.ShardKey(i % paymentdemo.Shards)), Value: body,
				Headers: []kafka.Header{{Key: paymentdemo.Header, Value: []byte(mode)}, {Key: "traceparent", Value: []byte(carrier.Get("traceparent"))}}})
			i++
		}
		err := writer.WriteMessages(ctx, messages...)
		for _, span := range spans {
			if err != nil {
				span.SetStatus(codes.Error, "rehearsal publish failed")
			}
			span.End()
		}
		if err != nil {
			return err
		}
	}
	return nil
}
