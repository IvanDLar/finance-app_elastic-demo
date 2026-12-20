package paymentqueue

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/segmentio/kafka-go"
)

type fakeAPI struct{ sent *sqs.SendMessageInput }

func (f *fakeAPI) SendMessage(_ context.Context, in *sqs.SendMessageInput, _ ...func(*sqs.Options)) (*sqs.SendMessageOutput, error) {
	f.sent = in
	return &sqs.SendMessageOutput{}, nil
}
func (*fakeAPI) ReceiveMessage(context.Context, *sqs.ReceiveMessageInput, ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error) {
	panic("unexpected receive")
}
func (*fakeAPI) DeleteMessage(context.Context, *sqs.DeleteMessageInput, ...func(*sqs.Options)) (*sqs.DeleteMessageOutput, error) {
	panic("unexpected delete")
}

func TestSendAndReceivePreserveMetadataAndDedup(t *testing.T) {
	api := &fakeAPI{}
	q := &Queue{Client: api, URL: "https://sqs.example.com/payments.fifo"}
	msg := kafka.Message{Key: []byte("account"), Value: []byte(`{"idempotency_key":"key","items":[]}`), Headers: []kafka.Header{
		{Key: "traceparent", Value: []byte("trace")}, {Key: "tracestate", Value: []byte("state")}, {Key: "coinleaf-checkout-rehearsal", Value: []byte("healthy")},
	}}
	if err := q.Send(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(api.sent.MessageGroupId) != "account" || len(aws.ToString(api.sent.MessageDeduplicationId)) != 64 {
		t.Fatal("invalid FIFO metadata")
	}
	original := aws.ToString(api.sent.MessageDeduplicationId)
	msg.Headers[0].Value = []byte("new trace")
	if DeduplicationID("account", msg.Value, msg.Headers) != original {
		t.Fatal("trace changed deduplication")
	}
	msg.Headers[2].Value = []byte("fault")
	if DeduplicationID("account", msg.Value, msg.Headers) == original {
		t.Fatal("rehearsal mode did not change deduplication")
	}
	if DeduplicationID("account", []byte(`{"idempotency_key":"key","items":[1]}`), nil) == original {
		t.Fatal("payload conflict was deduplicated")
	}
	received := Message(types.Message{Body: api.sent.MessageBody, MessageAttributes: api.sent.MessageAttributes, Attributes: map[string]string{"MessageGroupId": "account"}})
	if string(received.Key) != "account" || string(received.Value) != string(msg.Value) || len(received.Headers) != 3 {
		t.Fatal("lost message metadata")
	}
}
