// Package paymentqueue implements the FIFO transport for checkout requests.
package paymentqueue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/segmentio/kafka-go"
)

type API interface {
	SendMessage(context.Context, *sqs.SendMessageInput, ...func(*sqs.Options)) (*sqs.SendMessageOutput, error)
	ReceiveMessage(context.Context, *sqs.ReceiveMessageInput, ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error)
	DeleteMessage(context.Context, *sqs.DeleteMessageInput, ...func(*sqs.Options)) (*sqs.DeleteMessageOutput, error)
}

type Queue struct {
	Client API
	URL    string
}

func New(ctx context.Context, address string) (*Queue, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Host == "" || !strings.HasSuffix(u.Path, ".fifo") || u.RawQuery != "" || u.User != nil {
		return nil, errors.New("invalid FIFO queue URL")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, err
	}
	if cfg.Region == "" {
		return nil, errors.New("AWS region is required")
	}
	return &Queue{Client: sqs.NewFromConfig(cfg), URL: address}, nil
}

// Deduplication includes the complete payload and rehearsal mode so conflicting
// requests with the same key reach the database idempotency check.
func DeduplicationID(key string, body []byte, headers []kafka.Header) string {
	var input struct {
		IdempotencyKey string `json:"idempotency_key"`
	}
	_ = json.Unmarshal(body, &input)
	h := sha256.New()
	for _, part := range [][]byte{[]byte(key), []byte(input.IdempotencyKey), body} {
		_, _ = h.Write(part)
		_, _ = h.Write([]byte{0})
	}
	for _, header := range headers {
		if header.Key == "coinleaf-checkout-rehearsal" {
			_, _ = h.Write(header.Value)
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (q *Queue) Send(ctx context.Context, msg kafka.Message) error {
	attrs := map[string]types.MessageAttributeValue{}
	for _, h := range msg.Headers {
		if h.Key == "traceparent" || h.Key == "tracestate" || h.Key == "coinleaf-checkout-rehearsal" {
			attrs[h.Key] = types.MessageAttributeValue{DataType: aws.String("String"), StringValue: aws.String(string(h.Value))}
		}
	}
	_, err := q.Client.SendMessage(ctx, &sqs.SendMessageInput{QueueUrl: aws.String(q.URL), MessageBody: aws.String(string(msg.Value)), MessageGroupId: aws.String(string(msg.Key)), MessageDeduplicationId: aws.String(DeduplicationID(string(msg.Key), msg.Value, msg.Headers)), MessageAttributes: attrs})
	return err
}

func Message(m types.Message) kafka.Message {
	headers := make([]kafka.Header, 0, 3)
	for _, name := range []string{"traceparent", "tracestate", "coinleaf-checkout-rehearsal"} {
		if attr, ok := m.MessageAttributes[name]; ok && attr.StringValue != nil {
			headers = append(headers, kafka.Header{Key: name, Value: []byte(*attr.StringValue)})
		}
	}
	return kafka.Message{Key: []byte(m.Attributes[string(types.MessageSystemAttributeNameMessageGroupId)]), Value: []byte(aws.ToString(m.Body)), Headers: headers}
}

// Name returns the queue name without exposing the account or endpoint.
func (q *Queue) Name() string {
	u, err := url.Parse(q.URL)
	if err != nil {
		return "payments.fifo"
	}
	return path.Base(u.Path)
}
