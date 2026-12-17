package tasks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// mirrorDirs replaces each mirrored dir of the worktree with its source under the repos dir; a path the checkout lacks
// is skipped and a missing source only warns.
func (t *Tasks) mirrorDirs(ctx context.Context, repoDir, wtDir string, ws *WorktreeSetup) error {
	if t.paths == nil {
		return nil
	}

	for _, m := range ws.Mirror {
		if _, err := os.Lstat(filepath.Join(repoDir, m.Path)); err != nil {
			continue
		}

		src, dst := filepath.Join(t.paths.Repos, m.From), filepath.Join(wtDir, m.Path)

		if !isRealDir(src) {
			_, _ = fmt.Fprintf(t.errOut(), "patrol: mirror %s missing, keeping %s in %s\n", src, m.Path, wtDir)

			continue
		}

		if err := os.RemoveAll(dst); err != nil {
			return fmt.Errorf("remove %s: %w", dst, err)
		}

		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return fmt.Errorf("mkdir %s: %w", filepath.Dir(dst), err)
		}

		if err := run(ctx, repoDir, "cp", "-Rc", src, dst); err != nil {
			return err
		}
	}

	return nil
}
