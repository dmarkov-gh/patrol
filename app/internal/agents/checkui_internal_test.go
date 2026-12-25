package agents

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/repotest"
)

const (
	checkUIJob    = "scripts/jobs/store/check-ui"
	stepLine      = "finished typecheck (1.0s, exit 0)"
	uiLock        = "ui/package-lock.json"
	installedLock = "ui/node_modules/.package-lock.json"
	ciCall        = "--prefix ui ci --ignore-scripts"
	checkCall     = "--prefix ui run check"
)

// writeAged writes an empty file modified age ago.
func (r tree) writeAged(path string, age time.Duration) {
	r.t.Helper()
	r.write(path, "", 0o644)

	at := time.Now().Add(-age)
	if err := os.Chtimes(filepath.Join(r.root, path), at, at); err != nil {
		r.t.Fatal(err)
	}
}

func newCheckUITree(t *testing.T, npm string) (tree, *exec.Cmd) {
	t.Helper()

	script, err := os.ReadFile(repotest.Path("scripts", "jobs", "store", "check-ui"))
	if err != nil {
		t.Fatal(err)
	}

	r := tree{t: t, root: t.TempDir()}
	r.write(checkUIJob, string(script), 0o755)
	r.write("bin/npm", "#!/bin/sh\necho '"+stepLine+"'\n"+npm, 0o755)
	r.write("ui/node_modules/.bin/vite", "", 0o755)
	r.writeAged(installedLock, 2*time.Hour)
	r.writeAged(uiLock, 3*time.Hour)

	// -f keeps the user's zshenv from putting the real npm first.
	cmd := exec.CommandContext(t.Context(), "zsh", "-f", checkUIJob)
	cmd.Dir = r.root
	cmd.Env = append(os.Environ(), "PATH="+filepath.Join(r.root, "bin")+":"+os.Getenv("PATH"))

	return r, cmd
}

func TestCheckUIPrintsFinishedSteps(t *testing.T) {
	t.Parallel()

	t.Run("green", func(t *testing.T) {
		t.Parallel()

		// npm ends green only once the test has seen the step's line.
		r, cmd := newCheckUITree(t, "i=0\nwhile [ ! -f seen ]; do i=$((i+1)); [ $i -gt 200 ] && exit 3; sleep 0.05; done\n")

		pipe, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}

		if startErr := cmd.Start(); startErr != nil {
			t.Fatal(startErr)
		}

		out := bufio.NewReader(pipe)

		first, err := out.ReadString('\n')
		if err != nil || first != stepLine+"\n" {
			t.Fatalf("first line %q, err %v", first, err)
		}

		r.write("seen", "", 0o644)

		rest, err := io.ReadAll(out)
		if err != nil {
			t.Fatal(err)
		}

		if err := cmd.Wait(); err != nil || len(rest) != 0 {
			t.Fatalf("a green run: err %v, rest %q", err, rest)
		}
	})

	t.Run("red", func(t *testing.T) {
		t.Parallel()

		_, cmd := newCheckUITree(t, "i=1\nwhile [ $i -le 50 ]; do echo line$i; i=$((i+1)); done\nexit 2\n")

		out, err := cmd.Output()

		want := []string{stepLine}
		for i := 11; i <= 50; i++ {
			want = append(want, "line"+strconv.Itoa(i))
		}

		if cmd.ProcessState.ExitCode() != 1 || string(out) != strings.Join(want, "\n")+"\n" {
			t.Fatalf("a red run: err %v, out %q", err, out)
		}
	})

	t.Run("names", func(t *testing.T) {
		t.Parallel()

		_, cmd := newCheckUITree(t, `red() { printf '\033[31m%s\033[39m\n' "$1"; }
red ' FAIL  src/a.test.ts > suite > one'
red ' FAIL  src/a.test.ts > suite > one'
red ' FAIL  src/b.test.ts [ src/b.test.ts ]'
red '/w/ui/src/c.ts'
red '  1:5  error    no-unused  rule'
red '  12:1  warning  no-console  rule'
red ''
red 'src/d.ts(3,7): error TS2322: bad type'
red '+++ src/e.ts'
i=1
while [ $i -le 50 ]; do echo "  <div $i>"; i=$((i+1)); done
exit 1
`)

		out, err := cmd.Output()

		_, got, _ := strings.Cut(string(out), "  <div 50>\nfailed:\n")
		want := []string{
			" FAIL  src/a.test.ts > suite > one",
			" FAIL  src/b.test.ts [ src/b.test.ts ]",
			"/w/ui/src/c.ts:1:5  error    no-unused  rule",
			"/w/ui/src/c.ts:12:1  warning  no-console  rule",
			"src/d.ts(3,7): error TS2322: bad type",
			"+++ src/e.ts",
		}

		if cmd.ProcessState.ExitCode() != 1 || got != strings.Join(want, "\n")+"\n" {
			t.Fatalf("a red run: err %v, out %q", err, out)
		}
	})

	t.Run("cap", func(t *testing.T) {
		t.Parallel()

		_, cmd := newCheckUITree(t, "i=1\nwhile [ $i -le 205 ]; do echo \" FAIL  a.test.ts > $i\"; i=$((i+1)); done\nexit 1\n")

		out, err := cmd.Output()

		got := strings.Split(string(out), "\n")
		want := []string{" FAIL  a.test.ts > 200", "… 5 more", ""}

		if cmd.ProcessState.ExitCode() != 1 || !slices.Equal(got[max(0, len(got)-len(want)):], want) {
			t.Fatalf("a red run: err %v, out %q", err, out)
		}
	})
}

func TestCheckUIInstallsStaleModules(t *testing.T) {
	t.Parallel()

	newerLock := func(r tree) { r.writeAged(uiLock, time.Hour) }
	remove := func(path string) func(tree) {
		return func(r tree) {
			if err := os.Remove(filepath.Join(r.root, path)); err != nil {
				r.t.Fatal(err)
			}
		}
	}

	for name, c := range map[string]struct {
		stale func(tree)
		ci    int
	}{
		"newer lock": {stale: newerLock},
		"no vite":    {stale: remove("ui/node_modules/.bin/vite")},
		"no record":  {stale: remove(installedLock)},
		"failing ci": {stale: newerLock, ci: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, cmd := newCheckUITree(t, "echo \"$@\" >>calls\n[ \"$3\" != ci ] || exit "+strconv.Itoa(c.ci)+"\n")
			c.stale(r)

			out, err := cmd.Output()

			calls, readErr := os.ReadFile(filepath.Join(r.root, "calls"))
			if readErr != nil {
				t.Fatal(readErr)
			}

			if c.ci == 0 {
				if err != nil || string(out) != stepLine+"\n" || string(calls) != ciCall+"\n"+checkCall+"\n" {
					t.Fatalf("err %v, out %q, calls %q", err, out, calls)
				}

				return
			}

			if cmd.ProcessState.ExitCode() != 1 || !strings.Contains(string(out), "npm "+ciCall) ||
				!strings.HasSuffix(string(out), stepLine+"\n") || string(calls) != ciCall+"\n" {
				t.Fatalf("err %v, out %q, calls %q", err, out, calls)
			}
		})
	}
}
