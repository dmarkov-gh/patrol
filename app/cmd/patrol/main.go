// Command patrol is the task manager's command line.
package main

import (
	"os"

	"patrol"
	"patrol/internal/app"
	"patrol/internal/cli"
)

func main() {
	if code, ok := app.Shim(os.Args); ok {
		os.Exit(code)
	}

	os.Exit(cli.Main(os.Args[1:], patrol.Page()))
}
