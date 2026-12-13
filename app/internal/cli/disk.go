package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

// DiskCmd is `patrol disk`.
type DiskCmd struct {
	Check DiskCheck `cmd:"" help:"lists what is wrong with the file classes: a class past its budget or holding entries past its retention, an shared/items dir with no item row, bytes under _work in no class; exit 1 when any"`
}

// DiskCheck is `disk check`.
type DiskCheck struct{}

type diskChecker interface {
	DiskCheck(ctx context.Context) ([]string, error)
}

// Run prints each failure on its own line.
func (c *DiskCheck) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return runDiskCheck(k.Context, a.Patrol, os.Stdout)
}

var errDiskCheck = errors.New("disk check failed")

func runDiskCheck(ctx context.Context, c diskChecker, out io.Writer) error {
	lines, err := c.DiskCheck(ctx)
	if err != nil {
		return err
	}

	for _, l := range lines {
		fmt.Fprintln(out, l)
	}

	if len(lines) > 0 {
		return exitError{errDiskCheck, 1}
	}

	return nil
}
