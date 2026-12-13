package tasks

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"patrol/internal/config"
	"patrol/internal/paths"
)

const exampleDir = "local.example"

var (
	ErrLocalPath = errors.New("not a local path")
	ErrNoLocal   = errors.New("local/ is not a repo: run `scripts/patrol local init`")
)

// LocalPath returns a path inside local/ relative to it, with its commit subject.
func LocalPath(local, p string) (rel, subject string, err error) {
	if filepath.IsAbs(p) {
		r, rerr := filepath.Rel(local, p)
		if rerr != nil {
			return "", "", fmt.Errorf("%w: %q", ErrLocalPath, p)
		}

		p = r
	}

	rel = strings.TrimPrefix(filepath.Clean(p), paths.LocalDir+"/")

	switch first, _, _ := strings.Cut(rel, "/"); {
	case rel == ".", rel == paths.LocalDir, first == parentDir, first == dotGit:
		return "", "", fmt.Errorf("%w: %q; a file in local/", ErrLocalPath, p)
	}

	return rel, "Update " + rel, nil
}

// InitLocal seeds a missing config.yml and makes local/ a git repo with a first commit; false when it already is one.
func (t *Tasks) InitLocal(ctx context.Context) (bool, error) {
	if _, err := seedConfig(t.paths.Root); err != nil {
		return false, err
	}

	return initLocal(ctx, t.paths)
}

// Setup makes what a first start needs, without a database: config.yml from the example, local/ and _work/ as git
// repos, and .run/; seeded tells config.yml was written now.
func Setup(ctx context.Context, p *paths.Paths) (seeded bool, err error) {
	if seeded, err = seedConfig(p.Root); err != nil {
		return false, err
	}

	if _, err = initLocal(ctx, p); err != nil {
		return seeded, err
	}

	if werr := ensureWorkRepo(ctx, p.Work); werr != nil {
		return seeded, werr
	}

	if err := os.MkdirAll(p.Run, 0o750); err != nil {
		return seeded, fmt.Errorf("run dir: %w", err)
	}

	return seeded, nil
}

func initLocal(ctx context.Context, p *paths.Paths) (bool, error) {
	dir := p.Local

	if _, err := os.Stat(filepath.Join(dir, dotGit)); err == nil {
		return false, nil
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, fmt.Errorf("local: %w", err)
	}

	if err := seedLocal(p.Root, dir); err != nil {
		return false, err
	}

	if err := initRepo(ctx, dir); err != nil {
		return false, err
	}

	return true, commitIn(ctx, dir, ".", "Start local")
}

// seedConfig writes a missing config.yml from the example; true when it wrote one.
func seedConfig(root string) (bool, error) {
	if root == "" {
		return false, nil
	}

	dst := filepath.Join(root, config.FileName)
	if _, err := os.Lstat(dst); err == nil {
		return false, nil
	}

	data, err := os.ReadFile(filepath.Join(root, config.ExampleName))
	if err != nil {
		return false, fmt.Errorf("seed config: %w", err)
	}

	if err = os.WriteFile(dst, config.Commented(data), 0o600); err != nil { //nolint:gosec // dst is the checkout's config.yml
		return false, fmt.Errorf("seed config: %w", err)
	}

	return true, nil
}

// seedLocal copies local.example into dir with {{ROOT}} filled in, keeping the files dir already has.
func seedLocal(root, dir string) error {
	if root == "" {
		return nil
	}

	src := filepath.Join(root, exampleDir)

	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(src, p)
		if err != nil {
			return fmt.Errorf("example path: %w", err)
		}

		dst := filepath.Join(dir, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o750)
		}

		if _, err = os.Lstat(dst); err == nil {
			return nil
		}

		data, err := os.ReadFile(p) //nolint:gosec // p is under the checkout's local.example
		if err != nil {
			return fmt.Errorf("read example: %w", err)
		}

		//nolint:gosec // dst mirrors a path under local.example into local/
		return os.WriteFile(dst, bytes.ReplaceAll(data, []byte("{{ROOT}}"), []byte(root)), 0o600)
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("seed local: %w", err)
	}

	return nil
}

// CommitLocal commits a validated LocalPath in the local repo, if it changed; a failed commit puts the path's index
// entries back.
func (t *Tasks) CommitLocal(ctx context.Context, rel, subject string) error {
	if err := t.localRepo(); err != nil {
		return err
	}

	saved, err := saveIndex(ctx, t.paths.Local, rel)
	if err != nil {
		return err
	}

	if err = t.CommitLocalFiles(ctx, []string{rel}, subject); err != nil {
		if rerr := saved.restore(context.WithoutCancel(ctx)); rerr != nil {
			return errors.Join(err, rerr)
		}
	}

	return err
}

// CommitLocalFiles commits the validated LocalPaths in the local repo as one commit, if any changed.
func (t *Tasks) CommitLocalFiles(ctx context.Context, rels []string, subject string) error {
	if err := t.localRepo(); err != nil {
		return err
	}

	return commitPaths(ctx, t.paths.Local, rels, subject)
}

// localRepo guards every git call in local/: without its own .git, git acts on the parent repo.
func (t *Tasks) localRepo() error {
	if _, err := os.Stat(filepath.Join(t.paths.Local, dotGit)); err != nil {
		return ErrNoLocal
	}

	return nil
}
