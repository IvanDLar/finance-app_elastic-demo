// Package paymentdemo defines the internal rehearsal markers for synthetic checkouts.
package paymentdemo

import "strconv"

const (
	Header            = "coinleaf-checkout-rehearsal"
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

// Shards is also the partition count of the isolated EKS checkout topic.
const Shards = 12

func ShardKey(shard int) string {
	return "coinleaf-rehearsal-" + strconv.Itoa(shard)
}

func IsShardKey(key string) bool {
	for i := range Shards {
		if key == ShardKey(i) {
			return true
		}
	}
	return false
}
