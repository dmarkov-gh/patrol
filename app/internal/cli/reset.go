package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"text/tabwriter"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/diskuse"
	"patrol/internal/dispatch"
	"patrol/internal/paths"
	"patrol/internal/patrol"
	"patrol/internal/web"
)

var errNotRunning = errors.New("patrol is not running: start it with `scripts/start`, then send the reset")

// ResetCmd is `patrol reset`.
type ResetCmd struct {
	Go bool `help:"the fresh start itself: the running patrol turns every intake off, drains its work, keeps one snapshot, drops the history and restarts (the user's, refused in a session)"`
}

// Run prints what a fresh start drops and keeps; with --go it has the running patrol start one.
func (c *ResetCmd) Run(k *Ctx) error {
	if c.Go {
		board := dashboard.BoardPath(filepath.Join(k.Root, paths.RunDir))
		if _, live := dashboard.RunningBuild(board, time.Now()); !live {
			return errNotRunning
		}

		return patrol.Send(dispatch.CmdReset)
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	plan, err := a.Patrol.ResetPlan(k.Context)
	if perr := runReset(&plan, os.Stdout); perr != nil {
		return perr
	}

	return err
}

// runReset prints each class with what a fresh start drops from it, then the snapshot and what stays; it changes nothing.
func runReset(plan *web.ResetPlan, out io.Writer) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0) //nolint:mnd // column padding

	fmt.Fprintln(tw, "FEATURE\tCLASS\tCOUNT\tSIZE\tGOES")

	for i := range plan.Classes {
		c := &plan.Classes[i]
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", c.Feature, c.Class, c.Count, diskuse.Size(c.Bytes), c.What)
	}

	if err := tw.Flush(); err != nil {
		return fmt.Errorf("print classes: %w", err)
	}

	fmt.Fprintf(out, "\nSNAPSHOT\n%s replaces %d database copies\n", plan.Snapshot, plan.Copies)

	fmt.Fprintln(out, "\nSTAYS")

	for _, s := range plan.Stays {
		fmt.Fprintf(out, "%d %s\n", s.Count, s.What)
	}

	return nil
}
