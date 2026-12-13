// Package preview is the preview service a feature cleans the lane files of previews through.
package preview

import (
	"context"

	"patrol/internal/preview"
)

// OrphanLaneFiles lists the lane files in work no lane owns.
func OrphanLaneFiles(work string) []string { return preview.OrphanLaneFiles(work) }

// SweepLaneFiles deletes the orphan lane files in work and counts them.
func SweepLaneFiles(ctx context.Context, work string) (int, error) {
	return preview.SweepLaneFiles(ctx, work)
}
