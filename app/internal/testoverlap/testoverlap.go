// Package testoverlap lists tests of a Go package whose coverage another test's covers, each needing a reading.
package testoverlap

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"patrol/internal/proc"
)

const (
	// noExtra marks a candidate that covers nothing beyond the shared setup.
	noExtra = "(nothing beyond shared setup)"
	maxLine = 1 << 20
)

var errProfileLine = errors.New("bad profile line")

// Candidate is a test whose coverage Covered's covers.
type Candidate struct{ Test, Covered string }

// parseProfile reads the blocks with count > 0 of a cover profile as "file:range numstmt" keys.
func parseProfile(r io.Reader) (map[string]bool, error) {
	set := map[string]bool{}

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, maxLine), maxLine)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}

		block, count, ok := strings.CutLast(line, " ")
		if !ok {
			return nil, fmt.Errorf("%w %q", errProfileLine, line)
		}

		if count != "0" {
			set[block] = true
		}
	}

	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read profile: %w", err)
	}

	return set, nil
}

// shared returns the blocks every set holds.
func shared(sets map[string]map[string]bool) map[string]bool {
	out := map[string]bool{}
	first := true

	for _, s := range sets {
		if first {
			for b := range s {
				out[b] = true
			}

			first = false

			continue
		}

		for b := range out {
			if !s[b] {
				delete(out, b)
			}
		}
	}

	return out
}

func related(a, b string) bool {
	return strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

func subset(a, b map[string]bool) bool {
	for k := range a {
		if !b[k] {
			return false
		}
	}

	return true
}

// remainders drops the shared blocks from every set and returns the test names sorted.
func remainders(sets map[string]map[string]bool) (rest map[string]map[string]bool, names []string) {
	sh := shared(sets)
	rest = map[string]map[string]bool{}
	names = make([]string, 0, len(sets))

	for n, s := range sets {
		r := map[string]bool{}

		for b := range s {
			if !sh[b] {
				r[b] = true
			}
		}

		rest[n] = r
		names = append(names, n)
	}

	sort.Strings(names)

	return rest, names
}

// coveredBy names the first other test holding all of n's remaining blocks; of two equal remainders the later name
// yields to the earlier. A test and its own subtests are never compared.
func coveredBy(n string, names []string, rest map[string]map[string]bool) string {
	for _, o := range names {
		if o == n || len(rest[o]) == 0 || related(n, o) || !subset(rest[n], rest[o]) {
			continue
		}

		if len(rest[n]) == len(rest[o]) && o > n {
			continue
		}

		return o
	}

	return ""
}

// candidates lists each test whose blocks outside the shared ones lie within another test's.
func candidates(sets map[string]map[string]bool) []Candidate {
	rest, names := remainders(sets)

	var out []Candidate

	for _, n := range names {
		if len(rest[n]) == 0 {
			out = append(out, Candidate{n, noExtra})

			continue
		}

		if o := coveredBy(n, names, rest); o != "" {
			out = append(out, Candidate{n, o})
		}
	}

	return out
}

func goTest(ctx context.Context, dir, pkg string, args ...string) ([]byte, error) {
	full := append([]string{"test", "-trimpath", proc.TestTags, "-count=1"}, append(args, pkg)...)
	cmd := exec.CommandContext(ctx, "go", full...)
	cmd.Dir = dir

	var buf bytes.Buffer

	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()

	return buf.Bytes(), err
}

func runPattern(name string) string {
	parts := strings.Split(name, "/")
	for i, p := range parts {
		parts[i] = "^" + regexp.QuoteMeta(p) + "$"
	}

	return strings.Join(parts, "/")
}

func profileOf(ctx context.Context, dir, pkg, name, tmp string) (set map[string]bool, verbose []byte, err error) {
	prof := filepath.Join(tmp, "cover.out")

	verbose, err = goTest(ctx, dir, pkg, "-v", "-run", runPattern(name), "-coverprofile", prof)
	if err != nil {
		return nil, verbose, fmt.Errorf("%s: %w\n%s", name, err, verbose)
	}

	f, err := os.Open(prof)
	if err != nil {
		return nil, verbose, fmt.Errorf("open profile: %w", err)
	}
	defer f.Close()

	set, err = parseProfile(f)

	return set, verbose, err
}

var subRe = regexp.MustCompile(`(?m)^\s+--- (?:PASS|FAIL): (\S+) `)

// Run runs the tests of pkg one by one with `go test` in dir and lists the candidates.
func Run(ctx context.Context, dir, pkg string) ([]Candidate, error) {
	out, err := goTest(ctx, dir, pkg, "-list", ".")
	if err != nil {
		return nil, fmt.Errorf("go test -list: %w\n%s", err, out)
	}

	tmp, err := os.MkdirTemp("", "testoverlap")
	if err != nil {
		return nil, fmt.Errorf("temp dir: %w", err)
	}
	defer os.RemoveAll(tmp)

	sets := map[string]map[string]bool{}

	for line := range strings.SplitSeq(string(out), "\n") {
		name := strings.TrimSpace(line)
		if !strings.HasPrefix(name, "Test") || strings.Contains(name, " ") {
			continue
		}

		set, verbose, err := profileOf(ctx, dir, pkg, name, tmp)
		if err != nil {
			return nil, err
		}

		sets[name] = set

		for _, m := range subRe.FindAllSubmatch(verbose, -1) {
			sub := string(m[1])
			if !strings.HasPrefix(sub, name+"/") {
				continue
			}

			s, _, err := profileOf(ctx, dir, pkg, sub, tmp)
			if err != nil {
				return nil, err
			}

			sets[sub] = s
		}
	}

	return candidates(sets), nil
}
