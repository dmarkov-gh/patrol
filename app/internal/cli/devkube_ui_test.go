package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/app"
	"patrol/internal/card"
	"patrol/internal/containers"
	"patrol/internal/devkube"
	"patrol/internal/dockercli"
	"patrol/internal/gate"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
)

const uiRepo = "grp/ui"

func uiHost() devkube.Host {
	return devkube.Host{
		Repo: "grp/core", Image: "ui-stub:dev", Stub: []string{"Dockerfile"}, Builder: "node:20", Install: []string{"npm", "ci"},
		Watch: []string{"npm", "run", "watch"}, Name: "ui-watch", Ready: "build/index.html", Service: "ui", Port: 80,
		Sets: []string{"ui.path={rel}/build", "ui.image=ui-stub:dev"},
	}
}

// toolsDevkube is the default config with the values file --tools needs.
func toolsDevkube() *devkube.Config {
	c := devkube.DefaultConfig()
	c.Values = "devenv/values.demo.yaml"

	return c
}

// hostMakeApp is an app with a host entry for uiRepo and the resolved path of a worktree of uiRepo's checkout.
func hostMakeApp(t *testing.T) (a *app.App, resolved string) {
	t.Helper()

	a = stewardApp(t, "")
	a.Paths.Repos = t.TempDir()
	a.Devkube = toolsDevkube()
	a.Devkube.Hosts = map[string]devkube.Host{uiRepo: uiHost()}

	w := filepath.Join(a.Paths.Repos, uiRepo, ".claude", "worktrees", "b")
	for _, d := range []string{w, filepath.Join(a.Paths.Repos, uiRepo, ".git")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	resolved, err := filepath.EvalSymlinks(w)
	if err != nil {
		t.Fatal(err)
	}

	return a, resolved
}

// A tester's up or deploy on a host lease runs make in the host with the host repo, --tools and the entry's values.
func TestDevkubeStepUpOnHost(t *testing.T) {
	t.Parallel()

	a, resolved := hostMakeApp(t)
	host := &devkubeLease{claim: devkube.Claim{Host: "/repos/grp/core/wt"}}

	dir, repo, flags, err := host.hostMake(a, resolved, uiRepo, "deploy", []string{"--set", "a=b"})
	if err != nil || dir != "/repos/grp/core/wt" || repo != "grp/core" {
		t.Fatalf("hostMake = %q, %q, %v; want the host worktree and its repo", dir, repo, err)
	}

	want := []string{"--set", "a=b", "--tools", "--set", "ui.path=.claude/worktrees/b/build", "--set", "ui.image=ui-stub:dev"}
	if !slices.Equal(flags, want) {
		t.Errorf("flags = %v, want %v", flags, want)
	}

	_, _, flags, err = host.hostMake(a, resolved, uiRepo, "up", []string{"--tools"})
	if n := strings.Count(strings.Join(flags, " "), "--tools"); err != nil || n != 1 {
		t.Errorf("--tools given %d times: %v, %v", n, flags, err)
	}

	a.Devkube.Vars = map[string][]string{"grp/core": {"X=1"}}

	for _, c := range []struct {
		verb  string
		given []string
		want  int
	}{
		{"deploy", nil, 1},
		{"deploy", []string{"--vars"}, 1},
		{"up", nil, 0},
	} {
		_, _, flags, err = host.hostMake(a, resolved, uiRepo, c.verb, c.given)
		if n := strings.Count(strings.Join(flags, " "), "--vars"); err != nil || n != c.want {
			t.Errorf("%s %v: --vars given %d times, want %d: %v, %v", c.verb, c.given, n, c.want, flags, err)
		}
	}

	if _, _, _, err = host.hostMake(a, resolved, "grp/other", "up", nil); !errors.Is(err, devkube.ErrArg) {
		t.Errorf("a repo without an entry: %v, want a refusal", err)
	}
}

// The wait on a host entry's ready file under the UI worktree ends once it is there; a timeout names what is there.
func TestDevkubeUIReadyWait(t *testing.T) {
	t.Parallel()

	_, wt := hostMakeApp(t)
	ready := filepath.Join(wt, uiHost().Ready)
	done, cancel := context.WithCancel(t.Context())
	cancel()

	timedOut := func(want ...string) {
		t.Helper()

		err := waitFile(done, ready, devkube.UIReadyTimeout)
		if !errors.Is(err, errUINotBuilt) {
			t.Fatalf("waitFile = %v, want errUINotBuilt", err)
		}

		for _, w := range want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("waitFile = %v, want it to name %q", err, w)
			}
		}
	}

	dir := filepath.Dir(ready)

	timedOut(ready, "cannot list "+dir, "nearest parent "+wt+" has: nothing")

	if err := os.MkdirAll(filepath.Join(dir, "f"), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "f", "index.html"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	timedOut(ready, dir+" has: f/")

	for i := range 21 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("a%02d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	timedOut("a00, a01", "a19 and 2 more")

	if err := os.WriteFile(ready, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := waitFile(done, ready, devkube.UIReadyTimeout); err != nil {
		t.Errorf("waitFile with the ready file = %v", err)
	}
}

// Without a host lease, and for down, a call is as given.
func TestDevkubeStepUpWithoutHost(t *testing.T) {
	t.Parallel()

	a, resolved := hostMakeApp(t)

	for name, c := range map[string]struct {
		l    *devkubeLease
		verb string
	}{
		"no host": {&devkubeLease{}, "deploy"},
		"down":    {&devkubeLease{claim: devkube.Claim{Host: "/repos/grp/core/wt"}}, "down"},
	} {
		dir, repo, flags, err := c.l.hostMake(a, resolved, uiRepo, c.verb, []string{"--tools"})
		if err != nil || dir != resolved || repo != uiRepo || !slices.Equal(flags, []string{"--tools"}) {
			t.Errorf("%s: hostMake = %q, %q, %v, %v; want the call as given", name, dir, repo, flags, err)
		}
	}
}

// wantRefusal says err is a usage refusal wrapping target and naming text.
func wantRefusal(t *testing.T, what string, err, target error, text string) {
	t.Helper()

	var ee exitError

	if !errors.Is(err, target) || !errors.As(err, &ee) || ee.code != exitUsage || !strings.Contains(err.Error(), text) {
		t.Errorf("%s = %v, want a usage refusal naming %q", what, err, text)
	}
}

// quietContainers keeps devkube tests off the host's docker and its `ui-watch` container.
type quietContainers struct{ containers.Runtime }

func (quietContainers) RemoveArgv(*devkube.Host) []string { return []string{"true"} }

func (quietContainers) LogsArgv(*devkube.Host) []string { return []string{"true"} }

// uiUpApp is an app with a host entry for svc/core and two worktrees of a task, each a git repo.
func uiUpApp(t *testing.T) (a *app.App, wt, elsewhere string) {
	t.Helper()

	ctx := t.Context()
	a = stewardApp(t, "")
	a.Containers = quietContainers{dockercli.Runtime{}}
	a.Paths.Repos = t.TempDir()
	a.Cards = card.New(&card.Config{}, a.Paths, a.DB)
	a.Tasks = tasks.New(a.Paths, a.DB, a.Sessions, nil, a.Cards)
	a.Gate = &gate.Config{Contexts: []string{"kind-dev"}}
	a.Devkube = toolsDevkube()
	a.Devkube.Hosts = map[string]devkube.Host{"svc/core": uiHost()}

	if err := a.Cards.Create(ctx, &card.Card{Key: "A-1", Title: "t"}, "## Next\n"); err != nil {
		t.Fatal(err)
	}

	for _, b := range []string{"b", "other"} {
		if _, err := a.Tracker.EnsurePart(ctx, "A-1", "svc/core", b); err != nil {
			t.Fatal(err)
		}
	}

	wt, elsewhere = a.Tasks.Worktree("svc/core", "b"), a.Tasks.Worktree("svc/core", "other")
	repo := filepath.Join(a.Paths.Repos, "svc", "core")

	if err := os.MkdirAll(repo, 0o750); err != nil {
		t.Fatal(err)
	}

	gitAt(t, repo, "2026-01-01T00:00:00Z", "init", "-q")
	gitAt(t, repo, "2026-01-01T00:00:00Z", "commit", "-q", "--allow-empty", "-m", "root")

	for _, d := range []string{wt, elsewhere} {
		gitAt(t, repo, "2026-01-01T00:00:00Z", "worktree", "add", "-q", "-b", filepath.Base(d), d)
	}

	return a, wt, elsewhere
}

// ui-up refuses a session that is no tester step, a step without a lease, one whose lease has no host, and a worktree
// that is not the step's own, each before any docker call.
func TestDevkubeUIUpRefused(t *testing.T) {
	t.Parallel()

	a, wt, elsewhere := uiUpApp(t)

	wantRefusal(t, "ui-up outside a test step", runAs(t, a, "", "devkube", "ui-up", wt), devkube.ErrArg, "test step")
	wantRefusal(t, "ui-up from another task's chat", runAs(t, a, session.TaskChatName("B-2"), "devkube", "ui-up", wt),
		devkube.ErrArg, "research chat")

	tester := tracker.StepSession(7, tracker.RoleTester, 9)
	wantRefusal(t, "ui-up without the lease", runAs(t, a, tester, "devkube", "ui-up", wt), errNotHeld, "lease")

	plain := devkube.Claim{Context: "kind-dev", Namespace: "core", Task: "A-1", Part: 7, Worktree: wt, Session: "s"}
	if _, err := devkube.NewLeases(a.DB, a.Devkube).Take(t.Context(), &plain, nil); err != nil {
		t.Fatal(err)
	}

	gitInit(t, wt, "2026-01-01T00:00:00Z")
	gitInit(t, elsewhere, "2026-01-01T00:00:09Z")
	saveBaseline(t, a, wt)

	wantRefusal(t, "ui-up on a lease without a host", runAs(t, a, tester, "devkube", "ui-up", wt), devkube.ErrArg, "no devkube host")
	wantRefusal(t, "ui-up on another worktree", runAs(t, a, tester, "devkube", "ui-up", elsewhere), devkube.ErrArg,
		"not the step's own")

	gitAt(t, wt, "2026-01-01T00:00:20Z", "commit", "-q", "--allow-empty", "-m", "two")

	wantRefusal(t, "ui-up on the step's moved worktree", runAs(t, a, tester, "devkube", "ui-up", wt), errEdited, "differs")
}

// On the lease of a part with a released UI, ui-up on the part's worktree builds the UI worktree patrol made, and the
// deploy runs in the part's worktree with --tools and that UI's chart values.
func TestDevkubeStepReleasedUI(t *testing.T) {
	t.Parallel()

	a, wt, _ := uiUpApp(t)
	h := uiHost()
	h.Repo = "svc/core"
	a.Devkube.Hosts = map[string]devkube.Host{uiRepo: h}

	ui := a.Tasks.Worktree(uiRepo, "A-1-devkube")
	for _, d := range []string{ui, filepath.Join(a.Paths.Repos, uiRepo, ".git")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	resolved := evalPath(t, wt)

	held := devkube.Claim{Context: "kind-dev", Namespace: "core", Task: "A-1", Part: 7, Worktree: wt, Session: "s", Host: wt, UI: uiRepo}
	if _, err := devkube.NewLeases(a.DB, a.Devkube).Take(t.Context(), &held, nil); err != nil {
		t.Fatal(err)
	}

	saveBaseline(t, a, wt)

	k := &Ctx{Context: t.Context(), app: a, as: &caller{session: tracker.StepSession(7, tracker.RoleTester, 9)}}

	lease, got, dir, err := stepUIAdmit(k, a, resolved)
	if err != nil || got.Repo != "svc/core" || dir != evalPath(t, ui) || lease.uiPart != 7 {
		t.Fatalf("stepUIAdmit = %+v, %q, %v; want the entry of %s and its worktree %s", got, dir, err, uiRepo, ui)
	}

	dir, repo, flags, err := lease.hostMake(a, resolved, "svc/core", verbDeploy, nil)
	if err != nil || dir != wt || repo != "svc/core" {
		t.Fatalf("hostMake = %q, %q, %v; want the part's worktree and repo", dir, repo, err)
	}

	want := []string{"--tools", "--set", "ui.path=.claude/worktrees/A-1-devkube/build", "--set", "ui.image=ui-stub:dev"}
	if !slices.Equal(flags, want) {
		t.Errorf("flags = %v, want %v", flags, want)
	}
}

// A research chat's calls on the UI worktree or on its host reach the lease the chat took, with its namespace and host.
func TestDevkubeChatLease(t *testing.T) {
	t.Parallel()

	a, wt, elsewhere := uiUpApp(t)
	host := filepath.Join(t.TempDir(), "core")

	if err := os.MkdirAll(host, 0o750); err != nil {
		t.Fatal(err)
	}

	resolved, hostResolved := evalPath(t, wt), evalPath(t, host)
	chat := session.TaskChatName("A-1")

	held := devkube.Claim{Context: "kind-dev", Namespace: "core", Task: "A-1", Worktree: resolved, Session: chat, Host: host, HostAdded: true}
	if _, err := devkube.NewLeases(a.DB, a.Devkube).Take(t.Context(), &held, nil); err != nil {
		t.Fatal(err)
	}

	lease := func(sess string) *devkubeLease {
		return &devkubeLease{leases: devkube.NewLeases(a.DB, a.Devkube), a: a, claim: devkube.Claim{Context: "kind-dev", Task: "A-1", Session: sess}}
	}

	for _, w := range []string{resolved, hostResolved} {
		l := lease(chat)

		ok, err := l.chatLease(t.Context(), w)

		got := devkube.Claim{Namespace: l.claim.Namespace, Host: l.claim.Host, HostAdded: l.claim.HostAdded, Worktree: l.claim.Worktree}
		if want := (devkube.Claim{Namespace: "core", Host: host, HostAdded: true, Worktree: resolved}); err != nil || !ok || got != want {
			t.Errorf("chatLease(%s) = %v, %v, claim %+v; want %+v", w, ok, err, got, want)
		}
	}

	if ok, _ := lease("A-1").chatLease(t.Context(), resolved); ok {
		t.Error("the planner took the chat's lease")
	}

	if ok, _ := lease(chat).chatLease(t.Context(), evalPath(t, elsewhere)); ok {
		t.Error("an unrelated worktree matched the chat's lease")
	}
}

const chatHostMakefile = "DEVKUBE_NAMESPACE := core\ndevkube-up:\n\ttrue\ndevkube-deploy:\n\ttrue\ndevkube-down:\n\ttrue\n"

// chatHostApp is uiUpApp with a made host worktree of task A-1 in the host repo, its Makefile in place.
func chatHostApp(t *testing.T) (a *app.App, wt, host string) {
	t.Helper()

	a, wt, _ = uiUpApp(t)
	host = a.Tasks.Worktree("grp/core", "A-1-devkube")

	for _, d := range []string{host, filepath.Join(a.Paths.Repos, "svc", "core", ".git")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(host, "Makefile"), []byte(chatHostMakefile), 0o600); err != nil {
		t.Fatal(err)
	}

	return a, evalPath(t, wt), host
}

func containsAll(list []string, want ...string) bool {
	return !slices.ContainsFunc(want, func(w string) bool { return !slices.Contains(list, w) })
}

// chatHostClaim has the chat of A-1 claim the host for the UI part's worktree wt.
func chatHostClaim(t *testing.T, a *app.App, wt string) *devkubeLease {
	t.Helper()

	lease, err := newChatLease(a, caller{}, "A-1", wt)
	if err != nil {
		t.Fatal(err)
	}

	lease.claim.Session = session.TaskChatName("A-1")

	part, err := uiPart(t.Context(), a, "A-1", wt)
	if err != nil {
		t.Fatal(err)
	}

	h := a.Devkube.Hosts["svc/core"]
	if err = lease.hostClaim(t.Context(), a, &part, &h); err != nil {
		t.Fatalf("hostClaim: %v", err)
	}

	return lease
}

// The chat's ui-up claim on the UI part's worktree takes core with the host worktree, and its up then runs in the host
// with --tools and the UI's chart values.
func TestDevkubeChatUIUpOnHost(t *testing.T) {
	t.Parallel()

	a, wt, host := chatHostApp(t)
	lease := chatHostClaim(t, a, wt)

	got, err := devkube.NewLeases(a.DB, a.Devkube).Holder(t.Context(), "kind-dev", "core")
	if err != nil || got == nil {
		t.Fatalf("lease = %v, %v", got, err)
	}

	if got.Host != host || got.Worktree != wt || got.HostAdded || !got.Chat() {
		t.Errorf("lease = %+v; want the chat's with host %s, not added, worktree %s", got, host, wt)
	}

	_, mrepo, flags, err := lease.hostMake(a, wt, "svc/core", verbUp, nil)
	if err != nil || mrepo != "grp/core" {
		t.Fatalf("hostMake = %q, %v, %v; want the host repo", mrepo, flags, err)
	}

	if !containsAll(flags, "--tools", "ui.image=ui-stub:dev") {
		t.Errorf("flags %v lack --tools or the UI's values", flags)
	}
}

// A chat's down on its host lease runs the host's devkube-down and frees the lease.
func TestDevkubeChatDownReleases(t *testing.T) {
	t.Parallel()

	a, wt, host := chatHostApp(t)
	chat := session.TaskChatName("A-1")
	held := devkube.Claim{Context: "kind-dev", Namespace: "core", Task: "A-1", Worktree: wt, Session: chat, Host: host}

	if _, err := devkube.NewLeases(a.DB, a.Devkube).Take(t.Context(), &held, nil); err != nil {
		t.Fatal(err)
	}

	if err := runAs(t, a, chat, "devkube", "down", wt); err != nil {
		t.Fatalf("down: %v", err)
	}

	if l, _ := devkube.NewLeases(a.DB, a.Devkube).Holder(t.Context(), "kind-dev", "core"); l != nil {
		t.Errorf("lease left behind: %+v", l)
	}
}

func evalPath(t *testing.T, p string) string {
	t.Helper()

	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}

	return r
}

// gitInit makes wt a repo with one commit at date.
func gitInit(t *testing.T, wt, date string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(wt, "a.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// `init` in a linked worktree keeps it as it is.
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "one"}} {
		gitAt(t, wt, date, args...)
	}
}

// gitAt runs git in wt with date as the commit dates.
func gitAt(t *testing.T, wt, date string, args ...string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", wt}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}
