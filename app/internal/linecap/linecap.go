// Package linecap holds the line bounds of a repo's Go and UI files, read from its bounds.json.
package linecap

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// Max is the most lines an unlisted file may have.
	Max = 1000
	// near is how close to its bound a file is reported by Near.
	near = 100
	// boundsFile is relative to the repo root.
	boundsFile = "app/internal/linecap/bounds.json"
)

// Section is the bounds of one kind of file and what to do at them: Unlisted for a file under Max, Move for a listed one.
type Section struct {
	Unlisted string         `json:"unlisted"`
	Move     string         `json:"move"`
	Bounds   map[string]int `json:"bounds"`
}

// Bounds are the sections of bounds.json; Go and GoTest keys are relative to app/, UI keys to the repo root.
type Bounds struct {
	Go     Section `json:"go"`
	GoTest Section `json:"go_test"`
	UI     Section `json:"ui"`
}

// File is a file at or near its bound.
type File struct {
	Path         string
	Lines, Bound int
	Advice       string
}

// Load reads bounds.json of the repo at root; the error wraps fs.ErrNotExist when the repo has none.
func Load(root string) (*Bounds, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(boundsFile)))
	if err != nil {
		return nil, fmt.Errorf("line bounds: %w", err)
	}

	var b Bounds
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("line bounds: %s: %w", boundsFile, err)
	}

	return &b, nil
}

// Over is the fault of the file rel of n lines, "" within its bound.
func (s Section) Over(rel string, n int) string {
	bound, listed := s.Bounds[rel]

	switch {
	case !listed && n > Max:
		return fmt.Sprintf("%s has %d lines, over %d and not in %s; %s", rel, n, Max, boundsFile, s.Unlisted)
	case listed && n > bound:
		return fmt.Sprintf("%s has %d lines, over its bound %d in %s; %s and do not raise the bound, also when only "+
			"the merge of two worktrees broke it", rel, n, bound, boundsFile, s.Move)
	}

	return ""
}

// Near lists the files among paths with fewer than 100 lines of room under their bound.
func (b *Bounds) Near(root string, paths []string) ([]File, error) {
	var files []File

	err := b.each(root, paths, func(p, key string, s Section, lines int) {
		bound, advice := Max, s.Unlisted
		if listed, ok := s.Bounds[key]; ok {
			bound, advice = listed, s.Move
		}

		if bound-lines < near {
			files = append(files, File{Path: p, Lines: lines, Bound: bound, Advice: advice})
		}
	})

	return files, err
}

// Over lists the faults of the files among paths that are over their bound.
func (b *Bounds) Over(root string, paths []string) ([]string, error) {
	var faults []string

	err := b.each(root, paths, func(_, key string, s Section, lines int) {
		if fault := s.Over(key, lines); fault != "" {
			faults = append(faults, fault)
		}
	})

	return faults, err
}

// classify gives the section of the repo-relative path p and its key there.
func (b *Bounds) classify(p string) (s Section, key string, ok bool) {
	if rel, in := strings.CutPrefix(p, "app/"); in && strings.HasSuffix(rel, ".go") {
		dirs := strings.Split(path.Dir(rel), "/")
		if slices.ContainsFunc(dirs, func(d string) bool { return d == "testdata" || d == "node_modules" || d == "vendor" }) {
			return Section{}, "", false
		}

		if strings.HasSuffix(rel, "_test.go") {
			return b.GoTest, rel, true
		}

		return b.Go, rel, true
	}

	ext := path.Ext(p)
	ui := strings.HasPrefix(p, "ui/src/") && !strings.HasPrefix(p, "ui/src/api/") && (ext == ".ts" || ext == ".tsx")

	return b.UI, p, ui
}

// each calls fn for every bounded, existing regular file among the repo-relative paths.
func (b *Bounds) each(root string, paths []string, fn func(p, key string, s Section, lines int)) error {
	seen := map[string]bool{}

	for _, p := range paths {
		p = path.Clean(p)
		s, key, ok := b.classify(p)

		if !ok || seen[p] {
			continue
		}

		seen[p] = true
		full := filepath.Join(root, filepath.FromSlash(p))

		info, err := os.Lstat(full)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
			continue
		} else if err != nil {
			return fmt.Errorf("line bounds: %w", err)
		}

		data, err := os.ReadFile(full)
		if err != nil {
			return fmt.Errorf("line bounds: %w", err)
		}

		fn(p, key, s, bytes.Count(data, []byte("\n")))
	}

	return nil
}
