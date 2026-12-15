package main

import (
	"testing"

	"github.com/segmentio/kafka-go"
)

func TestPaymentMessagesUseStableUserPartition(t *testing.T) {
	user := "00000000-0000-0000-0000-000000000001"
	first := paymentMessage(user, []byte(`{"attempt":1}`), nil)
	second := paymentMessage(user, []byte(`{"attempt":2}`), nil)
	if string(first.Key) != user || string(second.Key) != user {
		t.Fatal("payment message must use the user ID as its key")
	}
	balancer := &kafka.Hash{}
	partitions := []int{0, 1, 2}
	if balancer.Balance(first, partitions...) != balancer.Balance(second, partitions...) {
		t.Fatal("same user must map to the same partition")
	}
}
