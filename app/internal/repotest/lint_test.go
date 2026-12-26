package repotest_test

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/repotest"
	"patrol/internal/testkit"
)

func TestLintScriptProgress(t *testing.T) {
	t.Parallel()

	needTools(t, "git", "zsh", "perl")

	dir := t.TempDir()
	copyRepoFile(t, dir, "scripts", "lint")
	writeFile(t, filepath.Join(dir, "app", ".keep"), "")
	gitInit(t, dir)

	const (
		analysis  = `level=debug msg="[goanalysis/analyze] go/analysis: a"`
		changed   = "lint: 1 of 2 packages changed since a green run"
		signalled = "go tool golangci-lint: signal: killed"
		once      = "lint progress: 1 analyses done"
		twice     = "lint progress: 2 analyses done"
		lint      = "tool -modfile=../tools/go.mod golangci-lint run"
	)

	// The stub is silent between its two halves until its stdin closes.
	stubs := t.TempDir()
	writeScript(t, filepath.Join(stubs, "go"), `#!/bin/sh
echo "$GL_DEBUG: $*"
echo '`+analysis+`' >&2
echo '`+changed+`' >&2
read -r _
echo '`+analysis+`' >&2
echo '`+signalled+`' >&2
echo end
exit 3
`)

	base := append(envWithout("PATROL_LINT_PROGRESS", "PATROL_CPUS", "GL_DEBUG", "PATH"),
		"PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"), "GL_DEBUG=exec", "GOLANGCI_LINT_CACHE=/c")

	for _, path := range []struct {
		name string
		args []string
		runs string
	}{
		{"all packages", nil, "run ./cmd/lintstale /c/patrol-green go " + lint},
		{"named packages", []string{"./x"}, lint + " ./x"},
	} {
		for _, c := range []struct {
			name          string
			env           []string
			running, ends []string
		}{
			{"every line", []string{"PATROL_LINT_PROGRESS=0"},
				[]string{once, changed}, []string{twice, signalled, twice}},
			{"the default interval", nil, []string{changed}, []string{signalled, twice}},
		} {
			t.Run(path.name+", "+c.name, func(t *testing.T) {
				t.Parallel()

				cmd := exec.CommandContext(t.Context(), "zsh",
					append([]string{"-f", filepath.Join(dir, "scripts", "lint")}, path.args...)...)

				var out strings.Builder

				cmd.Env, cmd.Stdout = append(slices.Clone(base), c.env...), &out
				stdin, err := cmd.StdinPipe()
				must(t, err)
				stderr, err := cmd.StderrPipe()
				must(t, err)
				must(t, cmd.Start())

				lines := readLines(stderr)

				got := make([]string, 0, len(c.running))

				for range c.running {
					line, _ := nextLine(t, lines)
					got = append(got, line)
				}

				if !slices.Equal(got, c.running) {
					t.Errorf("while golangci-lint runs: %q, want %q", got, c.running)
				}

				must(t, stdin.Close())

				if got = drain(t, lines); !slices.Equal(got, c.ends) {
					t.Errorf("after it: %q, want %q", got, c.ends)
				}

				if err := cmd.Wait(); cmd.ProcessState.ExitCode() != 3 {
					t.Errorf("exit %v, want golangci-lint's 3", err)
				}

				if want := "exec,goanalysis/analyze: " + path.runs + "\nend\n"; out.String() != want {
					t.Errorf("stdout %q, want %q", out.String(), want)
				}
			})
		}
	}
}

func TestLintScriptMemory(t *testing.T) {
	t.Parallel()

	needTools(t, "git", "zsh", "perl")

	dir := t.TempDir()
	copyRepoFile(t, dir, "scripts", "lint")
	writeFile(t, filepath.Join(dir, "app", ".keep"), "")
	gitInit(t, dir)

	stubs := t.TempDir()
	writeScript(t, filepath.Join(stubs, "go"), "#!/bin/sh\necho \"${GOMEMLIMIT-unset} $*\"\n")

	base := append(envWithout("PATROL_MEMORY_GIB", "GOMEMLIMIT", "PATROL_CPUS", "GL_DEBUG", "PATH"),
		"PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, c := range []struct {
		name, limit string
		env         []string
	}{
		{"a number", "4GiB", []string{"PATROL_MEMORY_GIB=4"}},
		{"unset", "unset", nil},
		{"not a number", "unset", []string{"PATROL_MEMORY_GIB=4GiB"}},
		{"zero", "unset", []string{"PATROL_MEMORY_GIB=0"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			cmd := exec.CommandContext(t.Context(), "zsh", "-f", filepath.Join(dir, "scripts", "lint"), "./x")

			cmd.Env = append(slices.Clone(base), c.env...)

			out, err := cmd.Output()
			must(t, err)

			if want := c.limit + " tool -modfile=../tools/go.mod golangci-lint run ./x\n"; string(out) != want {
				t.Errorf("stdout %q, want %q", out, want)
			}
		})
	}
}

func TestAppLintStreamsLint(t *testing.T) {
	t.Parallel()

	needTools(t, "git", "make")

	dir := t.TempDir()
	copyRepoFile(t, dir, "Makefile")
	writeFile(t, filepath.Join(dir, "app", ".keep"), "")

	const running = "lint is running"

	release := filepath.Join(dir, "release")
	writeScript(t, filepath.Join(dir, "scripts", "timed"), "#!/bin/sh\nshift\nexec \"$@\"\n")
	writeScript(t, filepath.Join(dir, "scripts", "lint"),
		"#!/bin/sh\necho '"+running+"'\nwhile [ -d app ] && [ ! -e release ]; do sleep 0.05; done\n")
	writeScript(t, filepath.Join(dir, "scripts", "jobs", "prompts", "nicks"), "#!/bin/sh\n")
	writeScript(t, filepath.Join(dir, "scripts", "deadcode"), "#!/bin/sh\n")
	gitInit(t, dir)

	stubs := t.TempDir()
	writeScript(t, filepath.Join(stubs, "go"), "#!/bin/sh\n")

	cmd := exec.CommandContext(t.Context(), "make", "app-lint")

	cmd.Dir = dir

	cmd.Env = append(envWithout("MAKEFLAGS", "MFLAGS", "MAKELEVEL", "PKGS", "PATH"),
		"PATH="+stubs+string(os.PathListSeparator)+os.Getenv("PATH"))
	stdout, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o600) })

	lines := readLines(stdout)

	for line := ""; line != running; {
		var open bool
		if line, open = nextLine(t, lines); !open {
			t.Fatal("make ended without the lint's line")
		}
	}

	writeFile(t, release, "")

	drain(t, lines)
	must(t, cmd.Wait())
}

// drain reads lines to the output's end.
func drain(t *testing.T, lines <-chan string) (rest []string) {
	t.Helper()

	for line, open := nextLine(t, lines); open; line, open = nextLine(t, lines) {
		rest = append(rest, line)
	}

	return rest
}

func must(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

func needTools(t *testing.T, tools ...string) {
	t.Helper()

	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(err)
		}
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o750))
	must(t, os.WriteFile(path, []byte(text), 0o600)) //nolint:gosec // a temp dir path
}

func writeScript(t *testing.T, path, text string) {
	t.Helper()
	writeFile(t, path, text)
	must(t, os.Chmod(path, 0o700))
}

func copyRepoFile(t *testing.T, dir string, elem ...string) {
	t.Helper()

	data, err := os.ReadFile(repotest.Path(elem...))
	must(t, err)
	writeFile(t, filepath.Join(append([]string{dir}, elem...)...), string(data))
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	must(t, exec.CommandContext(t.Context(), "git", "-C", dir, "init", "-q").Run())
}

func envWithout(names ...string) []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")

		return slices.Contains(names, k)
	})
}

// readLines sends each line of r and closes at r's end.
func readLines(r io.Reader) <-chan string {
	lines := make(chan string, 64)

	go func() {
		defer close(lines)

		for s := bufio.NewScanner(r); s.Scan(); {
			lines <- s.Text()
		}
	}()

	return lines
}

func nextLine(t *testing.T, lines <-chan string) (line string, open bool) {
	t.Helper()

	testkit.Eventually(t, "a line or the output's end", func() bool {
		select {
		case line, open = <-lines:
			return true
		default:
			return false
		}
	})

	return line, open
}
