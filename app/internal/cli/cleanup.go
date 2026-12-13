package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"text/tabwriter"
	"time"

	"patrol/internal/diskuse"
	"patrol/internal/features"
)

// CleanupCmd is `patrol cleanup`.
type CleanupCmd struct{}

// Run prints each class of each module in feature order, then what no class or module owns; it deletes nothing.
func (c *CleanupCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	unowned, err := a.Patrol.Unowned(k.Context)
	if err != nil {
		return err
	}

	return runCleanup(k.Context, a.Patrol.Reclaims(), unowned, time.Now(), os.Stdout)
}

func runCleanup(ctx context.Context, mods []features.Module, unowned features.Owned, now time.Time, out io.Writer) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0) //nolint:mnd // column padding

	fmt.Fprintln(tw, "FEATURE\tCLASS\tCOUNT\tSIZE\tKEEP\tHOLDS")

	var errs []error

	for i := range mods {
		for _, c := range mods[i].Reclaim {
			h, err := c.Held(ctx, now, c.Keep)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s %s: %w", mods[i].Name, c.Class, err))
			}

			keep := keepText(c.Keep)
			if c.OnRequest {
				keep = "on request"
			}

			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\t%s\n", mods[i].Name, c.Class, h.Count, diskuse.Size(h.Bytes), keep, c.What)
		}
	}

	if err := tw.Flush(); err != nil {
		return fmt.Errorf("print classes: %w", err)
	}

	fmt.Fprintln(out, "\nUNOWNED")

	for _, t := range unowned.Tables {
		fmt.Fprintf(out, "table %s\n", t)
	}

	for _, e := range unowned.Entries {
		fmt.Fprintf(out, "entry %s\n", e)
	}

	if len(unowned.Tables)+len(unowned.Entries) == 0 {
		fmt.Fprintln(out, "none")
	}

	return errors.Join(errs...)
}

// keepText prints whole days as 30d, else the duration; "-" for no age.
func keepText(d time.Duration) string {
	const day = 24 * time.Hour

	switch {
	case d <= 0:
		return "-"
	case d%day == 0:
		return strconv.FormatInt(int64(d/day), 10) + "d"
	}

	return d.String()
}
