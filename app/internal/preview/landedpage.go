package preview

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"time"
)

// LandedSlot is one of the two pages an expert call about a landed issue reads.
type LandedSlot string

const (
	LandedAfter  LandedSlot = "after"
	LandedBefore LandedSlot = "before"
)

// LandedPreviewPort is the first of the two landed pages' ports, past the last base page's.
const LandedPreviewPort = BasePreviewPort + LanePreviewPorts

// PageViewPort is the port offset of the page's read-only view, past the two landed pages'.
const PageViewPort = LandedPreviewPort + 2

// landedHolder is the name the landed pages hold their locks under.
const landedHolder = "landed"

func landedSlots() []LandedSlot { return []LandedSlot{LandedAfter, LandedBefore} }

// landedLock and landedLog stay outside the globs of orphanLaneNames.
func landedLock(work string, slot LandedSlot) string {
	return filepath.Join(stewardRun(work), "landed-"+string(slot)+".lock")
}

func landedLog(work string, slot LandedSlot) string {
	return filepath.Join(stewardRun(work), "landed-"+string(slot)+".log")
}

// landedBinName stays within the 15 characters Linux `ps comm=` keeps.
const landedBinName = "patrol-landed"

// LandedBaseBin is the binary of root that serves the page before a land; it sits directly in bin/, as patrol takes the
// root two levels above its executable.
func LandedBaseBin(root string) string { return filepath.Join(root, "bin", landedBinName) }

// StartLandedPage serves bin on the slot for life, replacing its earlier page, and returns its URL.
func (s *Host) StartLandedPage(ctx context.Context, slot LandedSlot, bin string, life time.Duration) (string, error) {
	if s.at == nil {
		return "", errNoPage
	}

	addr := s.at(s.pageAddr, LandedPreviewPort+slices.Index(landedSlots(), slot))

	lock, release, err := s.lockSlot(ctx, landedHolder, landedLock(s.paths.Work, slot))
	if release == nil {
		if err == nil {
			err = errPreviewStopped
		}

		return "", err
	}
	defer release()

	cmds := previewCmds(ctx, bin, "", lock, false, life, addr, "", "")
	s.withEpoch(cmds[0])

	if err := s.detachPreview(ctx, cmds[0], lock, landedHolder, addr, landedLog(s.paths.Work, slot)); err != nil {
		return "", err
	}

	return "http://" + addr + "/patrol", nil
}

// StopLandedPages ends both landed pages, silently when none runs.
func (s *Host) StopLandedPages(ctx context.Context) error {
	stop := func(slot LandedSlot) error {
		return stopAt(ctx, landedLock(s.paths.Work, slot), stopOpts{lane: landedHolder, ps: s.ps}, io.Discard)
	}

	return errors.Join(stop(LandedAfter), stop(LandedBefore))
}
