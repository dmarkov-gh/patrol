// Command withdrafts is `scripts/withdrafts [--draft PATH=FILE]… W PKG TEST…`.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"patrol/internal/proc"
	"patrol/internal/withdrafts"
)

// The shortest argument lists: --draft PATH=FILE, and W PKG TEST.
const (
	draftArgs = 2
	baseArgs  = 3
)

func main() {
	ctx, stop := signal.NotifyContext(proc.With(context.Background(), proc.NewHost()), os.Interrupt, syscall.SIGTERM)
	defer stop()

	o := &withdrafts.Options{Drafts: map[string]string{}}

	var rest []string

	args := os.Args[1:]
	for len(args) > 0 {
		if args[0] != "--draft" {
			rest, args = args, nil

			continue
		}

		if len(args) < draftArgs {
			fail(fmt.Errorf("%w: --draft needs PATH=FILE", withdrafts.ErrArgs))
		}

		rel, file, ok := strings.Cut(args[1], "=")
		if !ok {
			fail(fmt.Errorf("%w: --draft needs PATH=FILE, got %q", withdrafts.ErrArgs, args[1]))
		}

		o.Drafts[rel] = file
		args = args[draftArgs:]
	}

	if len(rest) < baseArgs {
		fail(fmt.Errorf("%w: usage: withdrafts [--draft PATH=FILE]… W PKG TEST…", withdrafts.ErrArgs))
	}

	o.Lane, o.Pkg, o.Tests = rest[0], rest[1], rest[2:]

	if err := withdrafts.Run(ctx, o, os.Stdout); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}
