package machine

import "context"

// Owners are the processes patrol knows an owner of.
type Owners interface {
	MachineOwners(ctx context.Context) (map[int]Owner, error)
}
