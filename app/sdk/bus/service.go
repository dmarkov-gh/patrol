package bus

import "context"

// Inbox runs the commands dropped in the inbox.
type Inbox interface {
	Inbox(ctx context.Context)
}
