package cli

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"strings"

	"patrol/internal/jobrun"
)

// JobCmd is `patrol job`.
type JobCmd struct {
	Runs JobRuns `cmd:"" help:"the newest runs of the agents' job scripts, of the owner or the job (feature/name) when named, with the output of each failure and of each run that printed something"`
}

// JobRuns is `job runs`.
type JobRuns struct {
	Target string `arg:"" optional:"" help:"the agent that owns the jobs, or one job as feature/name"`
	N      int    `short:"n" default:"20" help:"how many runs"`
}

// Run prints the runs, newest first, each failure and each run that printed something with its output.
func (c *JobRuns) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	runs, err := a.Patrol.Scripts().Runs(k.Context, c.Target, c.N)
	if err != nil {
		return err
	}

	for i := range runs {
		printRun(os.Stdout, &runs[i])
	}

	return nil
}

func printRun(w io.Writer, r *jobrun.Run) {
	fresh := ""
	if r.Fresh {
		fresh = " · new"
	}

	_, _ = fmt.Fprintf(w, "#%d %s%s\n", r.ID, runLine(r), fresh)

	out := strings.TrimSpace(r.Output)

	switch {
	case r.Exit != 0:
		_, _ = fmt.Fprintln(w, indent(cmp.Or(out, strings.TrimSpace(r.Error))))
	case out != "":
		_, _ = fmt.Fprintln(w, indent(out))
	}
}
