package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/paymentqueue"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
)

const queueVisibilitySeconds = 60
const queueProcessingLimit = 40 * time.Second

func (a *app) consumeSQS(ctx context.Context) {
	for ctx.Err() == nil {
		pollCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		out, err := a.queue.Client.ReceiveMessage(pollCtx, &sqs.ReceiveMessageInput{
			QueueUrl: aws.String(a.queue.URL), MaxNumberOfMessages: 1, WaitTimeSeconds: 20,
			VisibilityTimeout:           queueVisibilitySeconds,
			MessageAttributeNames:       []string{"All"},
			MessageSystemAttributeNames: []types.MessageSystemAttributeName{"MessageGroupId"},
		})
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				a.tel.Log(ctx, slog.LevelError, "payment queue read failed")
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
			}
			continue
		}
		for _, m := range out.Messages {
			processCtx, stop := context.WithTimeout(ctx, queueProcessingLimit)
			err := a.processSQS(processCtx, m)
			stop()
			if err != nil {
				// Leave the message invisible until the visibility timeout expires.
				// SQS redrives persistent failures to the configured FIFO DLQ.
				a.tel.Log(ctx, slog.LevelError, "payment processing failed; leaving message for retry")
			}
		}
	}
}

func (a *app) processSQS(ctx context.Context, m types.Message) (resultErr error) {
	msg := paymentqueue.Message(m)
	carrier := propagation.MapCarrier{}
	for _, h := range msg.Headers {
		if h.Key == "traceparent" || h.Key == "tracestate" {
			carrier.Set(h.Key, string(h.Value))
		}
	}
	parent := otel.GetTextMapPropagator().Extract(ctx, carrier)
	processCtx, span := a.tel.StartSQSConsumerSpan(parent, a.queue.Name())
	defer span.End()
	defer func() {
		if resultErr != nil {
			span.SetStatus(codes.Error, "payment processing failed")
		}
	}()
	var input checkoutInput
	if json.Unmarshal(msg.Value, &input) != nil {
		return errors.New("invalid payment message")
	}
	if _, err := uuid.Parse(input.UserID); err != nil {
		return errors.New("invalid payment user")
	}
	if _, err := uuid.Parse(input.IdempotencyKey); err != nil {
		return errors.New("invalid payment idempotency key")
	}
	if string(msg.Key) != input.UserID {
		return errors.New("payment group mismatch")
	}
	for _, h := range msg.Headers {
		if h.Key == paymentdemo.Header && string(msg.Key) != paymentdemo.UserID {
			return errors.New("invalid rehearsal group")
		}
	}
	if !a.handleCheckoutRehearsal(processCtx, msg) {
		if err := a.processMessage(processCtx, msg.Value); err != nil {
			return err
		}
	}
	if m.ReceiptHandle == nil {
		return errors.New("missing payment receipt")
	}
	_, err := a.queue.Client.DeleteMessage(ctx, &sqs.DeleteMessageInput{QueueUrl: aws.String(a.queue.URL), ReceiptHandle: m.ReceiptHandle})
	return err
}
