// Command start sets patrol up, builds it and execs `bin/patrol run`; scripts/start runs it. It never imports the root
// package, which embeds the page this build makes.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"patrol/internal/app"
	"patrol/internal/cmux"
	"patrol/internal/features"
	"patrol/internal/patrol"
	"patrol/internal/proc"
)

const (
	argCount  = 2 // the program and the patrol root
	exitUsage = 2
)

func main() {
	if len(os.Args) != argCount {
		fmt.Fprintln(os.Stderr, "usage: start ROOT")
		os.Exit(exitUsage)
	}

	root := context.Background() //nolint:forbidigo // the start command's root, wrapped with proc.Host below
	ctx, stop := signal.NotifyContext(proc.With(cmux.With(root, new(cmux.Client)), proc.NewHost()), os.Interrupt, syscall.SIGTERM)

	// `go run -C app` leaves the cwd in app/; the loop start execs runs from the root.
	err := os.Chdir(os.Args[1])

	var man *features.Manifest
	if err == nil {
		man, err = app.NewManifest()
	}

	if err == nil {
		err = patrol.Start(ctx, os.Args[1], man, os.Stderr)
	}

	stop()
	fmt.Fprintf(os.Stderr, "patrol: start refused: %v\n", err)
	os.Exit(1)
}
