package cli

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// StewardCmd is `patrol steward`: start and stop go through patrol, which keeps the steward in its own workspace.
type StewardCmd struct {
	Lane string `short:"l" placeholder:"LANE" help:"the issue's worktree, for preview"`

	Debrief StewardDebrief `cmd:"" write:"" help:"purged tasks not yet read; one's journal; marks it read"`
	Preview StewardPreview `cmd:"" help:"with -l LANE: serves the issue's page build with fixtures on a port of its own from the page port + 4, so issues run side by side"`
}

// StewardDebrief is `steward debrief`.
type StewardDebrief struct {
	Key  TaskKey `arg:"" optional:"" help:"the purged task"`
	Done *string `arg:"" optional:"" enum:"done" help:"mark its journal read"`
}

// Run lists the purged tasks, prints one's journal or marks it read.
func (c *StewardDebrief) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	key := string(c.Key)

	switch {
	case key == "" && c.Done != nil:
		return fmt.Errorf("%w: steward debrief [KEY [done]]", errUsage)
	case key == "":
		list, derr := a.Previews.Debriefs(k.Context)
		if derr != nil {
			return derr
		}

		for _, d := range list {
			fmt.Printf("%s purged %s, %d journal lines\n", d.Task, time.Unix(d.At, 0).Format("01-02 15:04"), strings.Count(d.Journal, "\n"))
		}

		return nil
	case c.Done != nil:
		return a.Previews.Debriefed(k.Context, key)
	}

	d, err := a.Previews.Debrief(k.Context, key)
	if err != nil {
		return exitError{err, exitUsage}
	}

	fmt.Print(d.Journal)

	return nil
}

// StewardPreview is `steward -l LANE preview`.
type StewardPreview struct {
	Serve StewardPreviewServe `cmd:"" default:"withargs" help:"serves the issue's page; without --dev it returns once the page serves and the page ends after 15 minutes (a rerun for the same issue replaces it; log _work/issues/preview-LANE.log)"`
	Stop  StewardPreviewStop  `cmd:"" help:"ends that issue's preview only"`
}

// StewardPreviewServe is `steward -l LANE preview`.
type StewardPreviewServe struct {
	Dev  bool `xor:"vite" help:"stay in the foreground and add vite on port + 2"`
	Live bool `xor:"vite" help:"stay in the foreground and serve the issue's live page on ports of its own, as patrol run starts it (log live-LANE.log)"`
}

// Run serves the lane's page.
func (c *StewardPreviewServe) Run(k *Ctx, s *StewardCmd) error {
	if s.Lane == "" {
		return fmt.Errorf("%w: steward -l LANE preview", errUsage)
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if c.Live {
		return a.Previews.ServeLive(k.Context, s.Lane)
	}

	return a.Previews.Preview(k.Context, s.Lane, c.Dev)
}

// StewardPreviewStop is `steward -l LANE preview stop`.
type StewardPreviewStop struct {
	Live bool `help:"end the issue's live page instead"`
}

// Run ends the lane's preview.
func (c *StewardPreviewStop) Run(k *Ctx, s *StewardCmd) error {
	if s.Lane == "" {
		return fmt.Errorf("%w: steward -l LANE preview stop", errUsage)
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if c.Live {
		return a.Previews.StopLivePage(k.Context, s.Lane)
	}

	return a.Previews.StopLane(k.Context, s.Lane, os.Stdout)
}
