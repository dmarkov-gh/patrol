package repotest

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Run is m.Run that then trims the binary's testlog: go test walks that log up to three times to key its cache,
// seconds for each 100k lines, most of them temp paths it skips.
func Run(m *testing.M) int {
	code := m.Run()

	if f := flag.Lookup("test.testlogfile"); f != nil && f.Value.String() != "" {
		if err := trimTestlogFile(f.Value.String()); err != nil {
			fmt.Fprintln(os.Stderr, "trim the testlog:", err)
		}
	}

	return code
}

// trimTestlogFile leaves the log of a module under the temp dir as is: its temp paths are cache inputs.
func trimTestlogFile(path string) error {
	temps, err := spellings(os.TempDir())
	if err != nil {
		return err
	}

	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("working dir: %w", err)
	}

	wds, err := spellings(wd)
	if err != nil {
		return err
	}

	for _, dir := range wds {
		if underAny(dir, temps) {
			return nil
		}
	}

	log, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read: %w", err)
	}

	if err := os.WriteFile(path, trimTestlog(log, temps), 0o600); err != nil {
		return fmt.Errorf("write: %w", err)
	}

	return nil
}

// spellings are dir cleaned and with its symlinks resolved, as macOS names its temp dir under both /var and /private/var.
func spellings(dir string) ([]string, error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve: %w", err)
	}

	return []string{filepath.Clean(dir), resolved}, nil
}

// trimTestlog drops the open and stat lines at or below temps and the repeats of a line since the last chdir, which
// relative names resolve against.
func trimTestlog(log []byte, temps []string) []byte {
	out := make([]byte, 0, len(log))
	seen := map[string]bool{}

	for line := range bytes.Lines(log) {
		text := strings.TrimSuffix(string(line), "\n")

		op, name, _ := strings.Cut(text, " ")
		switch op {
		case "chdir":
			clear(seen)
		case "open", "stat":
			if underAny(name, temps) {
				continue
			}
		}

		if !seen[text] {
			seen[text] = true

			out = append(out, line...)
		}
	}

	return out
}

// underAny is whether the absolute path is one of dirs or below it.
func underAny(path string, dirs []string) bool {
	if !filepath.IsAbs(path) {
		return false
	}

	for _, dir := range dirs {
		if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsLocal(rel) {
			return true
		}
	}

	return false
}
