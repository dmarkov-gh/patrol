package proc

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var errHostTemp = errors.New("no per-user temp dir")

// UseHostTemp points TMPDIR at the per-user temp dir and unsets GOTMPDIR: a sandboxed caller may write the inherited ones.
func UseHostTemp(ctx context.Context) error {
	return useHostTemp(ctx, func(ctx context.Context) (string, error) {
		out, err := Output(ctx, "/usr/bin/getconf", "DARWIN_USER_TEMP_DIR")

		return string(out), err
	})
}

func useHostTemp(ctx context.Context, lookup func(context.Context) (string, error)) error {
	out, err := lookup(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", errHostTemp, err)
	}

	dir := strings.TrimSpace(out)
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("%w: %q is not absolute", errHostTemp, dir)
	}

	if fi, serr := os.Stat(dir); serr != nil || !fi.IsDir() {
		return fmt.Errorf("%w: %q is no directory", errHostTemp, dir)
	}

	if err = os.Setenv("TMPDIR", filepath.Clean(dir)); err != nil {
		return fmt.Errorf("%w: %w", errHostTemp, err)
	}

	if err = os.Unsetenv("GOTMPDIR"); err != nil {
		return fmt.Errorf("%w: %w", errHostTemp, err)
	}

	return nil
}
