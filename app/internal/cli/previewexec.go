package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"patrol/internal/preview"
	"patrol/internal/version"
)

var errFixtureBin = errors.New("preview: no preview binary of this build")

const fixtureBinFix = "reload patrol, or run `make preview-lane ADDR=HOST:PORT` in this checkout"

// runInFixtureBin hands this command line to the preview binary of root, which must be a build of this commit.
func runInFixtureBin(root string) error {
	return handToFixtureBin(root, nil)
}

// runSelfInFixtureBin is runInFixtureBin that also takes a binary of another commit, saying so on stdout.
func runSelfInFixtureBin(root string) error {
	return handToFixtureBin(root, os.Stdout)
}

func handToFixtureBin(root string, stale io.Writer) error {
	rev, _ := version.Base()

	return execPreview(root, rev, os.Args[1:], stale, syscall.Exec)
}

// execPreview replaces this process, whose pid, locks, stdout and env the preview needs, with root's preview binary
// when that is a build of rev, or of another known commit and stale is set to be told which.
func execPreview(root, rev string, args []string, stale io.Writer,
	run func(bin string, argv, env []string) error,
) error {
	bin := preview.FixtureBin(root)

	got, err := version.FileBase(bin)
	if err != nil {
		return fmt.Errorf("%w: this build is commit %s: %w; %s", errFixtureBin, cmp.Or(rev, "unknown"), err, fixtureBinFix)
	}

	if rev == "" || got == "" || (got != rev && stale == nil) {
		return fmt.Errorf("%w: this build is commit %s, %s is commit %s; %s",
			errFixtureBin, cmp.Or(rev, "unknown"), bin, cmp.Or(got, "unknown"), fixtureBinFix)
	}

	if got != rev {
		if _, err := fmt.Fprintf(stale,
			"preview: this build is commit %s, %s is commit %s: the page is that commit's, "+
				"so a change it lacks is not on it\n", rev, bin, got); err != nil {
			return fmt.Errorf("preview: name the stale binary: %w", err)
		}
	}

	if err := run(bin, append([]string{bin}, args...), os.Environ()); err != nil {
		return fmt.Errorf("exec %s: %w", bin, err)
	}

	return nil
}
