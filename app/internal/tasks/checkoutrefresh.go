package tasks

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"patrol/internal/proc"
)

const (
	refreshTimeout   = 30 * time.Minute // per command, the default of repositories.refresh_timeout
	refreshWaitDelay = 10 * time.Second // a killed command's children may hold the log this long
)

// RefreshCheckout runs the repo's refresh commands in its checkout, one refresh at a time, logging to
// .run/refresh-REPO.log; a checkout dirty afterwards is an error and stays as it is.
func (t *Tasks) RefreshCheckout(ctx context.Context, repo string) error {
	R, err := t.paths.Repo(repo)
	if err != nil {
		return err
	}

	cmds := t.worktreeSetup(R).Refresh
	if len(cmds) == 0 {
		return nil
	}

	dir := t.paths.Run
	if err = os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}

	unlock, err := lockRefresh(filepath.Join(dir, "refresh.lock"))
	if err != nil {
		return err
	}
	defer unlock()

	logPath := filepath.Join(dir, "refresh-"+strings.ReplaceAll(filepath.ToSlash(repo), "/", "__")+".log")

	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("open %s: %w", logPath, err)
	}
	defer func() { _ = log.Close() }()

	err = t.refreshIn(ctx, R, cmds, log)
	if err != nil {
		fmt.Fprintf(log, "patrol: %v\n", err)
	}

	return err
}

func lockRefresh(path string) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open lock: %w", err)
	}

	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("lock %s: %w", path, err)
	}

	return func() { proc.UnlockClose(f) }, nil
}

// refreshIn runs cmds in dir in order and stops at the first failure; nothing is reverted.
func (t *Tasks) refreshIn(ctx context.Context, dir string, cmds [][]string, log io.Writer) error {
	status, err := git(ctx, dir, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("status of %s: %w", dir, err)
	}

	if strings.TrimSpace(status) != "" {
		fmt.Fprintf(log, "skipped: %s is dirty\n%s", dir, status)

		return nil
	}

	for _, argv := range cmds {
		fmt.Fprintf(log, "$ %s\n", strings.Join(argv, " "))

		if err = t.runRefresh(ctx, dir, argv, log); err != nil {
			return fmt.Errorf("%s in %s: %w", strings.Join(argv, " "), dir, err)
		}
	}

	status, err = git(ctx, dir, "status", "--porcelain")
	if err != nil {
		return fmt.Errorf("status of %s: %w", dir, err)
	}

	if strings.TrimSpace(status) != "" {
		return fmt.Errorf("%w: %s after refresh:\n%s", ErrDirty, dir, status)
	}

	return nil
}

func (t *Tasks) runRefresh(ctx context.Context, dir string, argv []string, log io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(t.refreshTimeout, refreshTimeout))
	defer cancel()

	if err := runHeld(ctx, dir, log, log, refreshWaitDelay, argv...); err != nil {
		return fmt.Errorf("run: %w", err)
	}

	return nil
}
