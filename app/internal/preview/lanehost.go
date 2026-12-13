package preview

import (
	"context"
	"fmt"
)

// LaneHost judges a lane's node modules and drops its preview under the work dir Work.
type LaneHost struct{ Work string }

// ModulesStale is the package's ModulesStale.
func (LaneHost) ModulesStale(ui string) bool { return ModulesStale(ui) }

// DropPreview ends the lane's preview and removes its port and files.
func (h LaneHost) DropPreview(ctx context.Context, lane string) error {
	if err := ReleaseLanePort(h.Work, lane); err != nil {
		return fmt.Errorf("release preview port of %s: %w", lane, err)
	}

	if err := RemoveLaneFiles(ctx, h.Work, lane); err != nil {
		return fmt.Errorf("remove preview files of %s: %w", lane, err)
	}

	return nil
}
