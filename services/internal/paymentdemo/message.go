// Package paymentdemo defines the internal rehearsal markers for synthetic checkouts.
package paymentdemo

const (
	Header          = "coinleaf-checkout-rehearsal"
	UserID          = "00000000-0000-0000-0000-00000000de00"
	Healthy         = "healthy"
	ProviderFailure = "provider_failure"
	LegacyTimeout   = "timeout" // Handle messages queued before provider failures were introduced.

	ProviderUnavailable = "rehearsal_unavailable"
)
