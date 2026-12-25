// Command lintstale is `lintstale STAMPS CMD…` from the module root: runs CMD on the packages with no green stamp in
// STAMPS (own files or imported declarations changed), on all with PATROL_LINT_ALL, and stamps them when it passes.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"patrol/internal/lintstale"
	"patrol/internal/proc"
)

const (
	minArgs   = 3 // the program name, STAMPS and CMD
	exitUsage = 2
)

func main() { os.Exit(run()) }

func run() int {
	if len(os.Args) < minArgs {
		fmt.Fprintln(os.Stderr, "usage: lintstale STAMPS CMD…")

		return exitUsage
	}

	ctx, stop := signal.NotifyContext(proc.With(context.Background(), proc.NewHost()), os.Interrupt, syscall.SIGTERM)
	defer stop()

	stamps, argv := os.Args[1], os.Args[2:]

	pkgs, err := lintstale.Packages(".")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	all := os.Getenv("PATROL_LINT_ALL") != ""
	due := lintstale.Due(stamps, pkgs, all)

	if all {
		fmt.Fprintf(os.Stderr, "lint: the whole module, %d packages\n", len(due))
	} else {
		fmt.Fprintf(os.Stderr, "lint: %d of %d packages due: files or imported declarations changed since a green run\n", len(due), len(pkgs))
	}

	if len(due) == 0 {
		return 0
	}

	for _, p := range due {
		argv = append(argv, p.Dir)
	}

	if err = proc.Attached(ctx, argv[0], argv[1:]...); err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			return ee.ExitCode()
		}

		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	if err = lintstale.Mark(stamps, due); err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	return 0
}
