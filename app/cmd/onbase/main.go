// Command onbase is `scripts/onbase W PKG TEST…`.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"patrol/internal/onbase"
	"patrol/internal/proc"
)

const (
	minArgs   = 4 // the program name, W, PKG and one TEST
	exitUsage = 2
)

func main() { os.Exit(run()) }

func run() int {
	ctx, stop := signal.NotifyContext(proc.With(context.Background(), proc.NewHost()), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) < minArgs {
		fmt.Fprintln(os.Stderr, "usage: onbase W PKG TEST…")

		return exitUsage
	}

	o := &onbase.Options{Lane: os.Args[1], Pkg: os.Args[2], Tests: os.Args[3:]}
	if err := onbase.Run(ctx, o, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)

		return 1
	}

	return 0
}
