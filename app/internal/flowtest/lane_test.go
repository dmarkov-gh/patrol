package flowtest_test

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"patrol/internal/checkout"
	"patrol/internal/flowtest"
	"patrol/internal/proc"
)

func TestMain(m *testing.M) { os.Exit(flowtest.Main(m)) }

const (
	branch = "steward-i7"
	start  = "main"
)

type addFunc func(ctx context.Context, repoDir, dir string, k checkout.Kind, branch, start string) error

// newRepo is a copy of the template's repo and the path of its lane i7, whose parent dir exists.
func newRepo(t *testing.T) (root, wt string) {
	t.Helper()

	root = t.TempDir()
	flowtest.NoErr(t, os.CopyFS(root, os.DirFS(flowtest.Template().Repo)))

	wt = filepath.Join(root, "_work", "issues", "lanes", "i7")
	flowtest.NoErr(t, os.MkdirAll(filepath.Dir(wt), 0o700))

	return root, wt
}

// gitCalls counts the git processes of add.
func gitCalls(t *testing.T, add func(ctx context.Context)) int {
	t.Helper()

	n := 0
	h := proc.NewHost()
	stop := h.TraceGit(func(string, []string) { n++ })

	add(proc.With(t.Context(), h))
	stop()

	return n
}

var stamp = regexp.MustCompile(`> \d+ [+-]\d{4}`)

// laneFacts is what git keeps of the lane wt of root, with root and the reflog times masked.
func laneFacts(t *testing.T, root, wt string) map[string]string {
	t.Helper()

	facts := map[string]string{}
	gitDir := filepath.Join(root, ".git")
	admin := filepath.Join(gitDir, "worktrees", "i7")
	mask := func(s string) string {
		s = strings.ReplaceAll(s, checkout.RealPath(root), "ROOT")

		return stamp.ReplaceAllString(s, "> TIME")
	}

	paths := []string{
		filepath.Join(wt, ".git"), filepath.Join(gitDir, "refs", "heads", branch), filepath.Join(gitDir, "logs", "refs", "heads", branch),
	}

	flowtest.NoErr(t, filepath.WalkDir(admin, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != "index" {
			paths = append(paths, path)
		}

		return err
	}))

	for _, path := range paths {
		data, err := os.ReadFile(path)
		flowtest.NoErr(t, err)

		facts[strings.TrimPrefix(path, root)] = mask(string(data))
	}

	for _, args := range []string{"status --porcelain", "ls-files -s", "worktree list --porcelain"} {
		facts[args] = mask(flowtest.Git(t, wt, strings.Fields(args)...))
	}

	return facts
}

func TestAddLaneMatchesGit(t *testing.T) {
	t.Parallel()

	var lanes [2]map[string]string

	for k, c := range []struct {
		add   addFunc
		calls int
	}{{checkout.Add, 1}, {flowtest.AddLane, 0}} {
		root, wt := newRepo(t)

		if got := gitCalls(t, func(ctx context.Context) {
			flowtest.NoErr(t, c.add(ctx, root, wt, checkout.ResetBranch, branch, start))
		}); got != c.calls {
			t.Errorf("%d git calls, want %d", got, c.calls)
		}

		flowtest.NoErr(t, proc.CheckLane(wt))

		lanes[k] = laneFacts(t, root, wt)
	}

	for name, want := range lanes[0] {
		if got, ok := lanes[1][name]; !ok || got != want {
			t.Errorf("%s: %q, git has %q", name, got, want)
		}
	}

	if len(lanes[1]) != len(lanes[0]) {
		t.Errorf("%d facts, git has %d", len(lanes[1]), len(lanes[0]))
	}

	if s := lanes[1]["status --porcelain"]; s != "" {
		t.Errorf("status %q, want clean", s)
	}
}

func TestAddLaneLeavesTheRestToGit(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name    string
		prepare func(t *testing.T, root, wt string)
		refused bool
	}{
		{"main moved", func(t *testing.T, root, _ string) {
			t.Helper()
			flowtest.Git(t, root, "commit", "-q", "--allow-empty", "-m", "next")
		}, false},
		{"branch exists", func(t *testing.T, root, _ string) {
			t.Helper()
			flowtest.Git(t, root, "checkout", "-q", "-b", branch)
			flowtest.Git(t, root, "commit", "-q", "--allow-empty", "-m", "old")
			flowtest.Git(t, root, "checkout", "-q", start)
		}, false},
		{"refs packed", func(t *testing.T, root, _ string) {
			t.Helper()
			flowtest.Git(t, root, "branch", branch)
			flowtest.Git(t, root, "pack-refs", "--all")
		}, false},
		{"hook", func(t *testing.T, root, _ string) {
			t.Helper()
			flowtest.Put(t, filepath.Join(root, ".git", "hooks", "README"), "")
		}, false},
		{"name registered", func(t *testing.T, root, wt string) {
			t.Helper()
			flowtest.NoErr(t, checkout.Add(t.Context(), root, wt, checkout.ResetBranch, branch, start))
			flowtest.NoErr(t, os.RemoveAll(wt))
		}, true},
		{"dir taken", func(t *testing.T, _, wt string) {
			t.Helper()
			flowtest.Put(t, filepath.Join(wt, "f"), "")
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			root, wt := newRepo(t)
			c.prepare(t, root, wt)

			var err error

			if got := gitCalls(t, func(ctx context.Context) {
				err = flowtest.AddLane(ctx, root, wt, checkout.ResetBranch, branch, start)
			}); got != 1 {
				t.Errorf("%d git calls, want git's own worktree add", got)
			}

			if c.refused {
				if err == nil {
					t.Error("no error where git refuses")
				}

				return
			}

			flowtest.NoErr(t, err)

			if head, want := flowtest.Git(t, wt, "rev-parse", branch), flowtest.Git(t, root, "rev-parse", start); head != want {
				t.Errorf("lane at %s, main at %s", head, want)
			}
		})
	}
}
