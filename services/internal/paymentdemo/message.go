// Package paymentdemo defines the internal rehearsal markers for synthetic checkouts.
package paymentdemo

const (
	Header            = "coinleaf-checkout-rehearsal"
	BrowserCheckout   = "browser_checkout"
	UserID            = "00000000-0000-0000-0000-00000000de00"
	Healthy           = "healthy"
	MappingRegression = "billing_country_mapping_regression"
	BillingCountryUS  = "US"

	// Rejections queued by the preceding release use the same faulty mapping.
	LegacyRejection = "payment_rejection"

	// Older messages may still be waiting in the same Kafka topic.
	LegacyProviderFailure = "provider_failure"
	LegacyTimeout         = "timeout"
)
