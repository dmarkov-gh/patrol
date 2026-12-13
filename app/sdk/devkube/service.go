package devkube

import (
	"context"

	"patrol/sdk/page"
	"patrol/sdk/tracker"
)

// Waits are what waits for docker and for a namespace of the kind cluster.
type Waits interface {
	// DockerSteps are the parts with an open step that needs docker.
	DockerSteps(ctx context.Context) []tracker.Item
	// WaitingParts are the parts waiting for the feature whose repo waits for docker.
	WaitingParts(ctx context.Context, feature string) []tracker.Item
	// LeaseNeeds are the live devkube leases on the kind cluster, one entry each.
	LeaseNeeds(ctx context.Context, cluster string) []string
}

// Leases frees the namespaces of the kind cluster.
type Leases interface {
	// CheckLeases tells the next task waiting for a namespace that it is free and returns the board rows.
	CheckLeases(ctx context.Context) ([]page.DevkubeRow, error)
}
