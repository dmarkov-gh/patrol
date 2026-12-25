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

// ChecksVolume holds the checks' temp files while mounted; a short constant, for unix socket paths and go test's cache.
const ChecksVolume = "/Volumes/patrol-tmp"

// TempVars points TMPDIR and GOTMPDIR at dir, or is nil when dir is no directory.
func TempVars(dir string) []string {
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return nil
	}

	return []string{"TMPDIR=" + dir, "GOTMPDIR=" + dir}
}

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
