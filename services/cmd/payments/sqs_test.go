package main

import (
	"context"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/example/finance-apm-demo/services/internal/paymentdemo"
	"github.com/example/finance-apm-demo/services/internal/paymentqueue"
	"github.com/example/finance-apm-demo/services/internal/telemetry"
)

type deleteRecorder struct{ deletes int }

func (*deleteRecorder) SendMessage(context.Context, *sqs.SendMessageInput, ...func(*sqs.Options)) (*sqs.SendMessageOutput, error) {
	panic("unexpected send")
}
func (*deleteRecorder) ReceiveMessage(context.Context, *sqs.ReceiveMessageInput, ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error) {
	panic("unexpected receive")
}
func (d *deleteRecorder) DeleteMessage(context.Context, *sqs.DeleteMessageInput, ...func(*sqs.Options)) (*sqs.DeleteMessageOutput, error) {
	d.deletes++
	return &sqs.DeleteMessageOutput{}, nil
}

func TestSQSPoisonIsNotAcknowledged(t *testing.T) {
	t.Setenv("LOG_PATH", t.TempDir()+"/payments.json")
	tel, err := telemetry.New(context.Background(), "payments")
	if err != nil {
		t.Fatal(err)
	}
	defer tel.Shutdown(context.Background())
	recorder := &deleteRecorder{}
	app := &app{tel: tel, queue: &paymentqueue.Queue{Client: recorder, URL: "queue"}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for _, body := range []string{"{", `{"user_id":"bad","idempotency_key":"bad"}`} {
		msg := types.Message{Body: aws.String(body), ReceiptHandle: aws.String("receipt"), Attributes: map[string]string{"MessageGroupId": paymentdemo.UserID}}
		if app.processSQS(ctx, msg) == nil || recorder.deletes != 0 {
			t.Fatal("poison message acknowledged")
		}
	}
}
