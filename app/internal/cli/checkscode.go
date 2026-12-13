package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"patrol/internal/issueflow"
	"patrol/internal/tracker"
)

// ChecksCode is `patrol checks code`.
type ChecksCode struct {
	Last   int    `short:"n" name:"last" default:"20" help:"how many ended issue code steps to read, the latest"`
	After  string `help:"only steps that ended at or after TIME (RFC3339 or 'YYYY-MM-DD HH:MM', local)"`
	Before string `help:"only steps that ended before TIME (RFC3339 or 'YYYY-MM-DD HH:MM', local)"`
}

// codeStep is a code step with a whole log and its test and lint calls.
type codeStep struct {
	step  tracker.Step
	calls []issueflow.CodeCall
}

// Run prints the test and lint call times of issue code steps and their medians.
func (c *ChecksCode) Run(k *Ctx) error {
	after, err := parseWallTime(c.After)
	if err != nil {
		return err
	}

	before, err := parseWallTime(c.Before)
	if err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	steps, err := a.Tracker.CodeSteps(k.Context, c.Last, after, before)
	if err != nil {
		return fmt.Errorf("code steps: %w", err)
	}

	read, skipped, err := readCodeSteps(a.Paths.Work, steps)
	if err != nil {
		return err
	}

	printCode(os.Stdout, read, skipped)

	return nil
}

func readCodeSteps(work string, steps []tracker.Step) (read []codeStep, skipped int, err error) {
	for i := range steps {
		st := &steps[i]

		calls, whole, err := issueflow.CodeCalls(tracker.StepLog(work, st.Item, st.Attempt, st.Step, st.Round))
		if err != nil {
			return nil, 0, fmt.Errorf("step of #%d: %w", st.Item, err)
		}

		if !whole {
			skipped++

			continue
		}

		read = append(read, codeStep{step: *st, calls: calls})
	}

	return read, skipped, nil
}

// codeTimes is the calls of one class: their count, those without a duration and the seconds of the rest.
type codeTimes struct {
	calls, untimed int
	secs           []float64
}

func classTimes(calls []issueflow.CodeCall, class string) codeTimes {
	var t codeTimes

	for _, c := range calls {
		if c.Class != class {
			continue
		}

		t.calls++

		if c.Timed {
			t.secs = append(t.secs, c.Took.Seconds())
		} else {
			t.untimed++
		}
	}

	return t
}

func sum(v []float64) float64 {
	var out float64
	for _, x := range v {
		out += x
	}

	return out
}

// printCode writes one line per step, newest first, and each class's totals.
func printCode(w io.Writer, steps []codeStep, skipped int) {
	ended := func(at int64) string { return time.Unix(at, 0).Format("2006-01-02 15:04:05") }
	classes := []string{issueflow.CodeTest, issueflow.CodeLint, issueflow.CodeBoth}

	if len(steps) == 0 {
		_, _ = fmt.Fprintf(w, "no data yet; %d steps skipped, log cut or gone\n", skipped)

		return
	}

	_, _ = fmt.Fprintf(w, "issue code steps, newest first (seconds): %d read, ended %s to %s; %d skipped, log cut or gone\n",
		len(steps), ended(steps[len(steps)-1].step.Ended), ended(steps[0].step.Ended), skipped)
	_, _ = fmt.Fprintln(w, "a duration includes waiting under load and, for a call queued behind another of the same message, "+
		"its time in that queue; parallel calls can add up to more than the wall")

	for i := range steps {
		st := &steps[i].step

		var b strings.Builder

		for _, class := range classes {
			t := classTimes(steps[i].calls, class)
			if t.calls == 0 {
				continue
			}

			_, _ = fmt.Fprintf(&b, " | %s calls=%d", class, t.calls)

			if len(t.secs) > 0 {
				_, _ = fmt.Fprintf(&b, " sum=%.1f median=%.1f", sum(t.secs), tracker.Median(t.secs))
			}

			if t.untimed > 0 {
				_, _ = fmt.Fprintf(&b, " no-duration=%d", t.untimed)
			}
		}

		_, _ = fmt.Fprintf(w, "  #%d %d-%s-%d %s wall=%d%s\n", st.Item, st.Attempt, st.Step, st.Round,
			ended(st.Ended), st.Ended-st.Started, b.String())
	}

	printCodeTotals(w, steps, classes)
}

func printCodeTotals(w io.Writer, steps []codeStep, classes []string) {
	_, _ = fmt.Fprintf(w, "\nover %d steps:\n", len(steps))

	for _, class := range classes {
		var (
			all  codeTimes
			sums []float64
		)

		for i := range steps {
			t := classTimes(steps[i].calls, class)
			all.calls += t.calls
			all.untimed += t.untimed
			all.secs = append(all.secs, t.secs...)

			if len(t.secs) > 0 {
				sums = append(sums, sum(t.secs))
			}
		}

		_, _ = fmt.Fprintf(w, "  %s calls=%d", class, all.calls)

		if len(sums) > 0 {
			_, _ = fmt.Fprintf(w, " total=%.1f median/call=%.1f median/step=%.1f over %d steps",
				sum(all.secs), tracker.Median(all.secs), tracker.Median(sums), len(sums))
		}

		if all.untimed > 0 {
			_, _ = fmt.Fprintf(w, " no-duration=%d", all.untimed)
		}

		_, _ = fmt.Fprintln(w)
	}
}
