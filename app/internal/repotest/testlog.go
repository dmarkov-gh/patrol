package repotest

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The operations of a testlog's lines that name a path.
const (
	opOpen  = "open"
	opStat  = "stat"
	opChdir = "chdir"
)

// Run is m.Run that then trims the binary's testlog: go test walks that log up to three times to key its cache,
// seconds for each 100k lines, most of them temp paths it skips.
func Run(m *testing.M) int {
	pkgDir, wdErr := os.Getwd()
	code := m.Run()

	if f := flag.Lookup(testlogFlag); f != nil && f.Value.String() != "" {
		err := wdErr
		if err == nil {
			err = trimTestlogFile(f.Value.String(), pkgDir)
		}

		if err != nil {
			fmt.Fprintln(os.Stderr, "trim the testlog:", err)
		}
	}

	return code
}

// trimTestlogFile keeps the temp paths of a module under the temp dir: they are cache inputs.
func trimTestlogFile(path, pkgDir string) error {
	temps, err := spellings(os.TempDir())
	if err != nil {
		return err
	}

	wds, err := spellings(pkgDir)
	if err != nil {
		return err
	}

	if slices.ContainsFunc(wds, func(dir string) bool { return underAny(dir, temps) }) {
		temps = nil
	}

	log, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) { // go test -list writes none
		return nil
	}

	if err != nil {
		return fmt.Errorf("read: %w", err)
	}

	log = trimTestlog(log, temps, pkgDir, newAppKeys(pkgDir, os.LookupEnv))
	if err := os.WriteFile(path, log, 0o600); err != nil { //nolint:gosec // go test names the file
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
// relative names resolve against. With keys it is keyTestlog.
func trimTestlog(log []byte, temps []string, pkgDir string, keys *appKeys) []byte {
	if keys != nil {
		return keyTestlog(log, temps, pkgDir, keys)
	}

	out := make([]byte, 0, len(log))
	seen := map[string]bool{}

	for line := range bytes.Lines(log) {
		text := strings.TrimSuffix(string(line), "\n")

		op, name, _ := strings.Cut(text, " ")
		switch op {
		case opChdir:
			clear(seen)
		case opOpen, opStat:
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

// keyTestlog is the log without the module's path: a read in a dir with a usable key becomes a getenv of that key, a
// chdir counts as a stat of its dir, and getenv PWD goes. The lines are sorted, so equal runs leave equal logs.
func keyTestlog(log []byte, temps []string, pkgDir string, keys *appKeys) []byte {
	header, lines, _ := strings.Cut(string(log), "\n")
	cwd := pkgDir

	var out []string

	for line := range strings.Lines(lines) {
		line = strings.TrimSuffix(line, "\n")
		op, name, _ := strings.Cut(line, " ")

		switch op {
		case opOpen, opStat:
			if !filepath.IsAbs(name) {
				name = filepath.Join(cwd, name)
			}
		case opChdir:
			cwd = name
			if name == pkgDir {
				continue
			}

			line = opStat + " " + name
		default:
			if line != "getenv PWD" {
				out = append(out, line)
			}

			continue
		}

		if underAny(name, temps) {
			continue
		}

		key, ok := keys.cover(name)
		if !ok {
			key, ok = keys.coverBuilt(name)
		}

		if ok {
			line = "getenv " + key
		} else if cwd != pkgDir && op != opChdir {
			line = op + " " + name
		}

		out = append(out, line)
	}

	slices.Sort(out)

	return []byte(strings.Join(append([]string{header}, slices.Compact(out)...), "\n") + "\n")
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
