// Package paymentdemo defines the internal rehearsal markers for synthetic checkouts.
package paymentdemo

const (
	Header    = "coinleaf-checkout-rehearsal"
	UserID    = "00000000-0000-0000-0000-00000000de00"
	Healthy   = "healthy"
	Rejection = "payment_rejection"

	// Older messages may still be waiting in the same Kafka topic.
	LegacyProviderFailure = "provider_failure"
	LegacyTimeout         = "timeout"
)
