package preview

import (
	"context"
	"errors"
	"fmt"
	"io"
)

// LaneHost judges a lane's node modules and drops its preview under the work dir Work.
type LaneHost struct {
	Work string
	// group reads a live page's processes; nil: proc.GroupCommands.
	group groupReader
}

// ModulesStale is the package's ModulesStale.
func (LaneHost) ModulesStale(ui string) bool { return ModulesStale(ui) }

// DropPreview ends the lane's preview and live page and removes their ports and files.
func (h LaneHost) DropPreview(ctx context.Context, lane string) error {
	if err := stopLive(ctx, h.Work, lane, h.group); err != nil {
		return err
	}

	if err := ReleaseLanePort(h.Work, lane); err != nil {
		return fmt.Errorf("release preview port of %s: %w", lane, err)
	}

	if err := RemoveLaneFiles(ctx, h.Work, lane); err != nil {
		return fmt.Errorf("remove preview files of %s: %w", lane, err)
	}

	return nil
}

// EndPreview ends the lane's previews and base page; its live page, files and port stay.
func (h LaneHost) EndPreview(ctx context.Context, lane string) error {
	if err := endPreview(ctx, h.Work, lane); err != nil {
		return fmt.Errorf("end preview of %s: %w", lane, err)
	}

	return nil
}

func endPreview(ctx context.Context, work, lane string) error {
	return errors.Join(stopLane(ctx, work, lane, nil, io.Discard),
		stopAt(ctx, baseLock(work, lane), stopOpts{lane: lane}, io.Discard))
}
