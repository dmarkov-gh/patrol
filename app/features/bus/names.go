package bus

// The commands the feature owns.
const (
	CmdDeliveryRetry      = "delivery-retry"
	CmdDeliveryCancel     = "delivery-cancel"
	CmdDeliveryDelete     = "delivery-delete"
	CmdSubscriptionRetry  = "subscription-retry"
	CmdSubscriptionCancel = "subscription-cancel"
)

// The jobs the feature owns.
const (
	JobBusPrune = "bus-prune"
	JobBus      = "bus"
)
