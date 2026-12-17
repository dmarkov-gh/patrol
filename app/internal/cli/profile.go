package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"patrol/internal/dispatch"
	"patrol/internal/paths"
	"patrol/internal/patrol"
	"patrol/internal/profile"
)

// topCPU is how many functions each CPU list shows.
const topCPU = 15

// ProfileCmd is `patrol profile`.
type ProfileCmd struct {
	Capture ProfileCapture `cmd:"" help:"have the running patrol save a capture now, recording its CPU profile for app.profile_command_span"`
	Show    ProfileShow    `cmd:"" help:"the Nth newest capture (default 1): pool stats against the one before, the top CPU functions and the share of a core, the SQLite CPU by calling function, goroutine stacks grouped by count, those waiting on a database connection first; --func PART prints only the cumulative time and CPU share of the matching functions"`
}

// ProfileCapture is `patrol profile capture`.
type ProfileCapture struct{}

// Run asks the running patrol for a capture.
func (*ProfileCapture) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return captureProfile(k.Context, k.runtimeSocket, patrol.Send, a.Patrol.CaptureSpan(), os.Stdout)
}

// captureProfile sends the capture command once the runtime socket shows a running patrol.
func captureProfile(ctx context.Context, socket func() (string, error), send func(string) error, span time.Duration, out io.Writer) error {
	if _, err := readRuntime(ctx, socket); err != nil {
		return err
	}

	if err := send(dispatch.CmdProfileCapture); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(out, "capture asked for: it records the CPU profile for %s; after that read it with patrol profile show 1\n", span)

	return nil
}

// ProfileShow is `patrol profile show [N]`.
type ProfileShow struct {
	N    int    `arg:"" optional:"" default:"1" help:"1 is the newest capture"`
	Func string `help:"print only the cumulative time and CPU share of the functions whose name contains this"`
}

// Run prints one capture; it reads the capture dir directly and opens no App.
func (c *ProfileShow) Run(k *Ctx) error {
	return showProfile(profile.Dir(filepath.Join(k.Root, paths.RunDir)), c.N, c.Func, os.Stdout)
}

func showProfile(dir string, n int, part string, out io.Writer) error {
	cur, prev, err := profile.Pair(dir, n)
	if err != nil {
		return err
	}

	cpu, err := profile.LoadCPU(filepath.Join(dir, cur.Name), topCPU)
	if err != nil {
		return err
	}

	_, _ = fmt.Fprintf(out, "capture %s\nat %s\nreason %s\n", cur.Name, cur.At, cur.Reason)

	if part != "" {
		if printCPUTotal(out, cpu) {
			printMatches(out, cpu, part)
		}

		return nil
	}

	if prev != nil {
		_, _ = fmt.Fprintf(out, "against %s\n", prev.Name)
	}

	printPools(out, cur, prev)
	printCPU(out, cpu)
	printGroups(out, cur)

	return nil
}

// printCPUTotal prints the sampled time over the recorded duration; false without a CPU profile.
func printCPUTotal(out io.Writer, cpu *profile.CPU) bool {
	if cpu == nil || cpu.Duration <= 0 {
		_, _ = fmt.Fprintln(out, "\nno CPU profile")

		return false
	}

	_, _ = fmt.Fprintf(out, "\ncpu %s over %s: %.1f%% of a core\n",
		cpu.Total.Round(time.Millisecond), cpu.Duration.Round(time.Millisecond), float64(cpu.Total)/float64(cpu.Duration)*percent)

	return true
}

func sampledShare(d time.Duration, cpu *profile.CPU) float64 {
	if cpu.Total <= 0 {
		return 0
	}

	return float64(d) / float64(cpu.Total) * percent
}

func printMatches(out io.Writer, cpu *profile.CPU, part string) {
	funcs := cpu.Match(part)
	if len(funcs) == 0 {
		funcs = []profile.Func{{Name: part + " (not in the samples)"}}
	}

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0) //nolint:mnd // column padding

	for _, f := range funcs {
		_, _ = fmt.Fprintf(tw, "  %s\t%.1f%%\t%s\n", f.Time.Round(time.Millisecond), sampledShare(f.Time, cpu), f.Name)
	}

	_ = tw.Flush()
}

func printCPU(out io.Writer, cpu *profile.CPU) {
	if !printCPUTotal(out, cpu) {
		return
	}

	printFuncs(out, "top by flat time", cpu.Flat)
	printFuncs(out, "top by cumulative time", cpu.Cum)
	printSQLCallers(out, cpu)
	printTasks(out, cpu)
}

func printTasks(out io.Writer, cpu *profile.CPU) {
	_, _ = fmt.Fprintln(out, "cpu by task")

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0) //nolint:mnd // column padding

	for _, t := range cpu.Tasks {
		_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\n", t.CPU.Round(time.Millisecond), t.SQL.Round(time.Millisecond), t.Name)
	}

	_ = tw.Flush()
}

func printSQLCallers(out io.Writer, cpu *profile.CPU) {
	_, _ = fmt.Fprintf(out, "sqlite by caller: %s, %.1f%% of the sampled cpu\n", cpu.SQL.Round(time.Millisecond), sampledShare(cpu.SQL, cpu))

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0) //nolint:mnd // column padding

	for _, c := range cpu.SQLCallers {
		from := ""
		if c.From != "" {
			from = "<- " + c.From
		}

		_, _ = fmt.Fprintf(tw, "  %s\t%s\t%s\n", c.Time.Round(time.Millisecond), c.Name, from)
	}

	_ = tw.Flush()
}

func printFuncs(out io.Writer, title string, funcs []profile.Func) {
	_, _ = fmt.Fprintln(out, title)

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0) //nolint:mnd // column padding

	for _, f := range funcs {
		_, _ = fmt.Fprintf(tw, "  %s\t%s\n", f.Time.Round(time.Millisecond), f.Name)
	}

	_ = tw.Flush()
}

func printPools(out io.Writer, cur, prev *profile.Capture) {
	_, _ = fmt.Fprintln(out, "\npools")

	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0) //nolint:mnd // column padding

	for _, d := range profile.Diff(cur, prev) {
		if prev == nil {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\n", d.Pool, d.Field, poolValue(d.Field, d.Cur))

			continue
		}

		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%+d\n", d.Pool, d.Field, poolValue(d.Field, d.Cur), poolValue(d.Field, d.Prev), d.Delta)
	}

	_ = tw.Flush()
}

func printGroups(out io.Writer, cur *profile.Capture) {
	groups := profile.Groups(cur.Goroutines)
	_, _ = fmt.Fprintf(out, "\ngoroutines: %d groups\n", len(groups))

	for _, g := range groups {
		mark := ""
		if g.DBWait {
			mark = " [waiting on database connection]"
		}

		if g.Task != "" {
			mark += " task " + g.Task
		}

		_, _ = fmt.Fprintf(out, "\n%d x [%s]%s\n%s\n", g.Count, g.Wait, mark, strings.Join(g.Stack, "\n"))
	}
}

func poolValue(field string, v int64) string {
	if field == "WaitDuration" {
		return time.Duration(v).String()
	}

	return strconv.FormatInt(v, 10)
}
