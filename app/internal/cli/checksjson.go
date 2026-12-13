package cli

import (
	"os"

	"patrol/internal/jsoncheck"
	"patrol/internal/proc"
)

// ChecksJSON is `patrol checks json`.
type ChecksJSON struct{}

// Run checks the JSON syntax of the files the part's branch changed against origin's default branch.
func (c *ChecksJSON) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	w, err := stepMakeDir(k.Context, a, k.caller())
	if err != nil {
		return err
	}

	if err = proc.CheckConfig(k.Context, w); err != nil {
		return exitError{err, exitUsage}
	}

	if err = jsoncheck.Changed(k.Context, w, os.Stdout); err != nil {
		return exitError{err, 1}
	}

	return nil
}
