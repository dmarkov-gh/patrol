// Package jsoncheck parses the JSON files a branch changed.
package jsoncheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"patrol/internal/proc"
)

// ErrFailed is a JSON file that does not parse.
var ErrFailed = errors.New("a changed JSON file does not parse")

// Changed parses each .json file of the worktree w that differs from the merge-base with origin's default branch,
// deleted files left out, and prints a line per bad file and a summary; an error when one is bad or git fails.
func Changed(ctx context.Context, w string, out io.Writer) error {
	names, err := changedJSON(ctx, w)
	if err != nil {
		return err
	}

	root, err := os.OpenRoot(w)
	if err != nil {
		return fmt.Errorf("worktree: %w", err)
	}

	defer func() { _ = root.Close() }()

	var checked, failed int

	var ok []string

	for _, name := range names {
		data, found := readRegular(root, name)
		if !found {
			continue
		}

		checked++

		ok = append(ok, name)

		if perr := parseOneJSON(data); perr != nil {
			failed++

			fmt.Fprintf(out, "%s: %v\n", name, perr)
		}
	}

	fmt.Fprintf(out, "json: %d checked, %d failed", checked, failed)

	if checked > 0 {
		fmt.Fprintf(out, ": %s", strings.Join(ok, ", "))
	}

	fmt.Fprintln(out)

	if failed > 0 {
		return fmt.Errorf("%w: %d of %d", ErrFailed, failed, checked)
	}

	return nil
}

// changedJSON is the sorted .json files of worktree w that differ from the merge-base, untracked ones included.
func changedJSON(ctx context.Context, w string) ([]string, error) {
	base, err := proc.Git(ctx, w, "merge-base", "refs/remotes/origin/HEAD", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("origin's default branch: %w", err)
	}

	changed, err := proc.GitRaw(ctx, w, "diff", "--name-only", "-z", "--no-renames", "--diff-filter=d", base)
	if err != nil {
		return nil, fmt.Errorf("changed files: %w", err)
	}

	others, err := proc.GitRaw(ctx, w, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, fmt.Errorf("untracked files: %w", err)
	}

	names := slices.DeleteFunc(strings.Split(changed+others, "\x00"), func(n string) bool {
		return n == "" || !strings.HasSuffix(n, ".json")
	})
	slices.Sort(names)

	return slices.Compact(names), nil
}

// readRegular reads a regular file by a path that stays inside root; a link, a deletion and any other kind are skipped.
func readRegular(root *os.Root, name string) ([]byte, bool) {
	fi, err := root.Lstat(name)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}

	data, err := root.ReadFile(name)
	if err != nil {
		return nil, false
	}

	return data, true
}

// parseOneJSON parses data as exactly one JSON value and names the line of a syntax error, never the file's text.
func parseOneJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))

	var v any
	if err := dec.Decode(&v); err != nil {
		return jsonError(data, err)
	}

	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return lineError{lineOf(data[:dec.InputOffset()]), "data after the first value"}
	}

	return nil
}

func jsonError(data []byte, err error) error {
	if se, ok := errors.AsType[*json.SyntaxError](err); ok {
		off := min(int(se.Offset), len(data))

		return lineError{lineOf(data[:off]), se.Error()}
	}

	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return lineError{lineOf(data), "unexpected end of file"}
	}

	return err
}

// lineError is a parse error at a line of the file.
type lineError struct {
	line int
	msg  string
}

func (e lineError) Error() string { return fmt.Sprintf("line %d: %s", e.line, e.msg) }

// lineOf is the line number the end of data falls on.
func lineOf(data []byte) int { return 1 + bytes.Count(data, []byte("\n")) }
