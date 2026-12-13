package bus

import (
	"time"

	"patrol/sdk"
)

// Section is the bus section of config.yml: the common blocks and the keys the feature declares.
type Section struct {
	sdk.Common `yaml:",inline"`

	QueuedGrace          time.Duration `yaml:"queued_grace" doc:"how long a delivered message may go unacked before a nudge"`
	DeliveryAttempts     int           `yaml:"delivery_attempts" doc:"redeliveries a message gets before it fails"`
	DeliveryKeep         time.Duration `yaml:"delivery_keep" doc:"how long a settled delivery of no item or task stays"`
	DeliveryFailedKeep   time.Duration `yaml:"delivery_failed_keep" doc:"how long a failed delivery of no item or task stays"`
	ActionTTL            time.Duration `yaml:"action_ttl" doc:"how long a read session action may stay unanswered"`
	SubscriptionFailures int           `yaml:"subscription_failures" doc:"failed deliveries in a row that end a subscription as failed"`
	SettledWindow        time.Duration `yaml:"settled_window" doc:"how far back the bus page lists settled deliveries"`
	LiveResult           time.Duration `yaml:"live_result" doc:"how long a read or failed delivery stays on the board"`
	ClosedWindow         time.Duration `yaml:"closed_window" doc:"how far back the bus page lists closed subscriptions"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{} }
