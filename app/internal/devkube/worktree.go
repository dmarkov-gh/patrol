package devkube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/proc"
)

const (
	ownerRW fs.FileMode = 0o600
	nulList             = "-z"
)

// Baseline is a part's worktree as its test step started: HEAD, and a copy of each file that was already changed.
type Baseline struct {
	Head  string          `json:"head"`
	Files map[string]File `json:"files,omitempty"`
}

// File is the content of a changed file at the snapshot; Gone for a file the worktree had deleted.
type File struct {
	Gone bool        `json:"gone,omitempty"`
	Mode fs.FileMode `json:"mode,omitempty"`
	Data []byte      `json:"data,omitempty"`
}

// BaselinePath is where the step's baseline lives in its item dir: devkube-N.json, or devenv-N.json while only that
// file exists.
func BaselinePath(itemDir string, step int64) string {
	path := filepath.Join(itemDir, "steps", fmt.Sprintf("devkube-%d.json", step))
	if _, err := os.Lstat(path); err == nil {
		return path
	}

	old := filepath.Join(itemDir, "steps", fmt.Sprintf("devenv-%d.json", step))
	if _, err := os.Lstat(old); err == nil {
		return old
	}

	return path
}

// Capture reads the worktree's HEAD and its changed files.
func Capture(ctx context.Context, wt string) (*Baseline, error) {
	head, err := proc.Git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("head of %s: %w", wt, err)
	}

	paths, err := changedPaths(ctx, wt)
	if err != nil {
		return nil, err
	}

	s := &Baseline{Head: strings.TrimSpace(head), Files: map[string]File{}}

	for _, p := range paths {
		f, rerr := readFile(wt, p)
		if rerr != nil {
			return nil, rerr
		}

		s.Files[p] = f
	}

	return s, nil
}

// Save writes the baseline to path.
func (s *Baseline) Save(path string) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}

	if err = os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}

	return nil
}

// LoadBaseline reads a saved baseline.
func LoadBaseline(path string) (*Baseline, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("snapshot: %w", err)
	}

	var s Baseline
	if err = json.Unmarshal(raw, &s); err != nil {
		return nil, fmt.Errorf("baseline %s: %w", path, err)
	}

	return &s, nil
}

func readFile(wt, p string) (File, error) {
	full := filepath.Join(wt, p)

	info, err := os.Lstat(full)
	if errors.Is(err, fs.ErrNotExist) {
		return File{Gone: true}, nil
	}

	if err != nil {
		return File{}, fmt.Errorf("snapshot %s: %w", p, err)
	}

	if !info.Mode().IsRegular() {
		return File{Mode: info.Mode()}, nil
	}

	data, err := os.ReadFile(full)
	if err != nil {
		return File{}, fmt.Errorf("snapshot %s: %w", p, err)
	}

	return File{Mode: info.Mode().Perm(), Data: data}, nil
}

// changedPaths are the worktree's modified, deleted and untracked paths against HEAD.
func changedPaths(ctx context.Context, wt string) ([]string, error) {
	var paths []string

	for _, args := range [][]string{
		{"diff", "--name-only", nulList, "--no-renames", "HEAD"},
		{"ls-files", nulList, "--others", "--exclude-standard"},
	} {
		out, err := proc.Git(ctx, wt, args...)
		if err != nil {
			return nil, fmt.Errorf("changes of %s: %w", wt, err)
		}

		for p := range strings.SplitSeq(out, "\x00") {
			if p != "" {
				paths = append(paths, p)
			}
		}
	}

	slices.Sort(paths)

	return slices.Compact(paths), nil
}

// Changes are the paths whose state differs from the snapshot, and whether HEAD moved.
func (s *Baseline) Changes(ctx context.Context, wt string) (paths []string, headMoved bool, err error) {
	head, err := proc.Git(ctx, wt, "rev-parse", "HEAD")
	if err != nil {
		return nil, false, fmt.Errorf("head of %s: %w", wt, err)
	}

	now, err := changedPaths(ctx, wt)
	if err != nil {
		return nil, false, err
	}

	for p := range s.Files {
		if !slices.Contains(now, p) {
			now = append(now, p)
		}
	}

	for _, p := range now {
		cur, rerr := readFile(wt, p)
		if rerr != nil {
			return nil, false, rerr
		}

		if was, ok := s.Files[p]; !ok || was.Gone != cur.Gone || !bytes.Equal(was.Data, cur.Data) {
			paths = append(paths, p)
		}
	}

	slices.Sort(paths)

	return paths, strings.TrimSpace(head) != s.Head, nil
}

// Revert puts the worktree back as the snapshot was taken: HEAD reset, edited tracked files restored, new files removed,
// the files that were changed at the snapshot rewritten. It returns what it changed and whether HEAD had moved.
func (s *Baseline) Revert(ctx context.Context, wt string) (paths []string, headMoved bool, err error) {
	paths, headMoved, err = s.Changes(ctx, wt)
	if err != nil {
		return nil, false, err
	}

	if headMoved {
		if _, err = proc.Git(ctx, wt, "reset", "--hard", s.Head); err != nil {
			return paths, true, fmt.Errorf("reset %s: %w", wt, err)
		}
	}

	var errs []error

	for _, p := range paths {
		if rerr := s.restore(ctx, wt, p); rerr != nil {
			errs = append(errs, rerr)
		}
	}

	return paths, headMoved, errors.Join(errs...)
}

func (s *Baseline) restore(ctx context.Context, wt, p string) error {
	full := filepath.Join(wt, p)

	if f, ok := s.Files[p]; ok {
		if f.Gone {
			return removeFile(full)
		}

		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return fmt.Errorf("restore %s: %w", p, err)
		}

		if err := os.WriteFile(full, f.Data, max(f.Mode, ownerRW)); err != nil {
			return fmt.Errorf("restore %s: %w", p, err)
		}

		if err := os.Chmod(full, f.Mode); err != nil {
			return fmt.Errorf("restore %s: %w", p, err)
		}

		return nil
	}

	if _, err := proc.Git(ctx, wt, "cat-file", "-e", s.Head+":"+p); err != nil {
		return removeFile(full)
	}

	if _, err := proc.Git(ctx, wt, "restore", "--source="+s.Head, "--staged", "--worktree", "--", p); err != nil {
		return fmt.Errorf("restore %s: %w", p, err)
	}

	return nil
}

func removeFile(full string) error {
	if err := os.Remove(full); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", full, err)
	}

	return nil
}
