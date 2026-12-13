package cli

import (
	"fmt"
	"io"
	"os"
	"time"

	"patrol/internal/tracker"
)

// ChecksMain is `patrol checks main`.
type ChecksMain struct {
	Last int `short:"n" name:"last" default:"10" help:"how many warm runs to show, the latest"`
}

// Run prints the recorded warm runs of main's checks.
func (c *ChecksMain) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	runs, err := a.Tracker.MainRuns(k.Context, c.Last)
	if err != nil {
		return err
	}

	printMainRuns(os.Stdout, runs)

	return nil
}

const mainRunShort = 8

// printMainRuns prints each run with its commands: result, start with its date, seconds; "-" for an unknown start.
func printMainRuns(w io.Writer, runs []tracker.MainRun) {
	if len(runs) == 0 {
		fmt.Fprintln(w, "no data yet")

		return
	}

	for i := range runs {
		r := &runs[i]
		fmt.Fprintf(w, "%s %s ended %s, %d min\n", r.Head[:min(len(r.Head), mainRunShort)], r.Result,
			time.Unix(r.Ended, 0).Format(machineTime), r.Minutes)

		for j := range r.Runs {
			run := &r.Runs[j]

			start, took := "-", fmt.Sprintf("%ds", run.Seconds)
			if run.Started != 0 {
				start = time.Unix(run.Started, 0).Format(machineTime)
			}

			if run.Result == tracker.ResSkipped {
				took = ""
			}

			fmt.Fprintf(w, "  %s %s start %s %s\n", tracker.WallKey(run.Cmd), run.Result, start, took)
		}
	}
}
