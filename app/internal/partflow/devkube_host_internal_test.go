package partflow

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"patrol/internal/bus"
	"patrol/internal/devkube"
	"patrol/internal/dockercli"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

// hostRig is a devkubeRig whose part repo is also the devkube host of itself: the checkout holds the Makefile.
func hostRig(t *testing.T) *rig {
	t.Helper()

	r := devkubeRig(t)

	put(t, filepath.Join(r.Paths.Repos, partRepo, "Makefile"), devkubeMakefile)

	cfg := toolsConfig()
	cfg.Hosts = map[string]devkube.Host{partRepo: {
		Repo: partRepo, Image: "ui-stub:dev", Stub: []string{"Dockerfile"}, Builder: "node:20", Install: []string{"npm", "ci"},
		Watch: []string{"npm", "run", "watch"}, Name: "ui-watch", Ready: "build/index.html", Service: "ui", Port: 80,
		Login: "dev@example.org", Sets: []string{"ui.path={rel}"},
	}}

	r.with(func(d *Deps) {
		d.Devkube = cfg
		d.RemoveWatch = func(h *devkube.Host) ([]string, error) { return dockercli.Runtime{}.RemoveArgv(h), nil }
	})

	return r
}

// toolsConfig is the default config with the values file --tools needs.
func toolsConfig() *devkube.Config {
	c := devkube.DefaultConfig()
	c.Values = "devenv/values.demo.yaml"

	return c
}

// recordDown has r's teardown argv recorded instead of started.
func recordDown(r *rig) *[]string {
	cmds := new([]string)
	r.f.ExecDown = func(_ context.Context, argv []string, _ io.Writer) error {
		*cmds = append(*cmds, strings.Join(argv, " "))

		return nil
	}

	return cmds
}

// cleanDown is the step end's take-down of the lease l.
func cleanDown(ctx context.Context, r *rig, l *devkube.Lease) {
	r.f.DevDowns[l.Part] = true
	r.f.CleanDevkube(ctx, l, fmt.Sprintf("devkube down #%d", l.Part), l.Part)
}

// uiPart files a part of the host repo that tests on the host part named host, "" for a fresh host worktree.
func uiPart(t *testing.T, r *rig, name, host string) tracker.Item {
	t.Helper()

	ids, err := r.T.FileParts(t.Context(), "T-1", "planner", []tracker.PartSpec{{Name: name, Repo: partRepo, Branch: "T-1-" + name,
		Title: "Part " + name, Items: []string{"add " + name}, DoneWhen: []string{name + " exists"}, Size: tracker.SizeS,
		Test: []string{"the picker shows the secrets"}, Host: host}})
	noErr(t, err)

	return r.take(t, ids[0])
}

// A part of a repo with a host entry leases the host's namespace: a fresh KEY-devkube worktree made after the lease is
// taken, or the worktree of the sibling part its spec names.
func TestDevkubeTargetHost(t *testing.T) {
	t.Parallel()

	r := hostRig(t)
	ctx := t.Context()

	ui := uiPart(t, r, "ui", "")
	fresh := r.st.worktrees.Worktree(partRepo, "T-1-devkube")

	got, skip, err := r.f.DevkubeTarget(ctx, &ui)
	if err != nil || skip != "" || got.Host != fresh || !got.Added || got.NS != "core" || got.WT != r.f.Dir(&ui) {
		t.Fatalf("target = %+v, skip %q, %v; want the fresh host %s, to add, in core", got, skip, err, fresh)
	}

	if _, serr := os.Stat(fresh); serr == nil {
		t.Fatal("reading the target made the host worktree")
	}

	checkFreshHostClaim(t, r, &ui, fresh)
}

// checkFreshHostClaim says the claim holds the lease with the host marked added, and only then makes the host worktree.
func checkFreshHostClaim(t *testing.T, r *rig, ui *tracker.Item, fresh string) {
	t.Helper()

	held, err := r.claim(t.Context(), ui)
	if err != nil || held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	l, _ := r.f.leases.Holder(t.Context(), "kind-dev", "core")
	if l == nil || l.Host != fresh || !l.HostAdded || l.Worktree != r.f.Dir(ui) {
		t.Fatalf("lease %+v, want the host %s added and the part's own worktree", l, fresh)
	}

	if _, serr := os.Stat(fresh); serr != nil {
		t.Fatalf("the host worktree after the claim: %v", serr)
	}
}

// chatHostLease has the research chat of T-1 hold core on a host worktree patrol made for the UI part ui.
func chatHostLease(t *testing.T, r *rig, ui *tracker.Item) (host string) {
	t.Helper()

	host = r.st.worktrees.Worktree(partRepo, "T-1-devkube")
	_, _, _, err := r.st.worktrees.CreateWorktree(t.Context(), partRepo, "T-1-devkube") //nolint:dogsled // only its error matters
	noErr(t, err)
	put(t, filepath.Join(host, "Makefile"), devkubeMakefile)

	got, err := r.f.leases.Take(t.Context(), &devkube.Claim{Context: "kind-dev", Namespace: "core", Task: "T-1",
		Worktree: r.f.Dir(ui), Session: "chat-T-1", Host: host, HostAdded: true}, nil)
	if err != nil || !got.Got {
		t.Fatalf("chat lease = %+v, %v", got, err)
	}

	return host
}

// A research chat that is over has its host taken down, the host worktree patrol made removed and its lease freed.
func TestSettleDevkubeChat(t *testing.T) {
	t.Parallel()

	r := hostRig(t)
	cmds := recordDown(r)
	ctx := t.Context()

	ui := uiPart(t, r, "ui", "")
	host := chatHostLease(t, r, &ui)
	dead := false

	r.st.leaseStale = func(context.Context) (func(devkube.Lease) string, map[string]string, error) {
		return devkube.Stale(map[string]string{"T-1": "parts"}, func(string) bool { return !dead }, nil), nil, nil
	}

	r.f.SettleDevkube(ctx)
	r.E.Flights().Wait()

	if l, _ := r.f.leases.Holder(ctx, "kind-dev", "core"); l == nil || len(*cmds) != 0 {
		t.Fatalf("a live chat's lease was taken down: %+v, %v", l, *cmds)
	}

	dead = true

	r.f.SettleDevkube(ctx)
	r.E.Flights().Wait()

	joined := strings.Join(*cmds, "\n")
	if !strings.Contains(joined, "docker rm -f ui-watch") || !strings.Contains(joined, "devkube-down") || !strings.Contains(joined, host) {
		t.Errorf("the chat's host is not taken down:\n%s", joined)
	}

	if _, serr := os.Stat(host); !os.IsNotExist(serr) {
		t.Errorf("the host worktree patrol made stays: %v", serr)
	}

	if l, _ := r.f.leases.Holder(ctx, "kind-dev", "core"); l != nil {
		t.Errorf("lease left behind: %+v", l)
	}
}

// failedSetup is Worktrees whose setup ends with err.
type failedSetup struct {
	Worktrees

	err error
}

func (s failedSetup) CreateWorktree(context.Context, string, string) (dir, base string, behind int, err error) {
	return "", "", 0, fmt.Errorf("make setup: %w", s.err)
}

// A host worktree that is not made frees the lease; only a setup no stop cut blocks the step.
func TestStoppedHostSetupNoBlock(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name    string
		err     error
		results []string
	}{
		{"stopped", proc.ErrStopped, nil},
		{"failed", os.ErrPermission, []string{tracker.ResBlocked}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r := hostRig(t)
			ctx := t.Context()
			ui := uiPart(t, r, "ui", "")
			r.st.worktrees = failedSetup{r.st.worktrees, c.err}

			held, err := r.claim(ctx, &ui)
			if err != nil || !held {
				t.Fatalf("claim: held %v, %v", held, err)
			}

			if l, _ := r.f.leases.Holder(ctx, "kind-dev", "core"); l != nil {
				t.Errorf("lease left behind: %+v", l)
			}

			steps, err := r.T.AllSteps(ctx, ui.ID)
			noErr(t, err)

			results := make([]string, 0, len(steps))
			for k := range steps {
				results = append(results, steps[k].Result)
			}

			if !slices.Equal(results, c.results) {
				t.Errorf("step results %q, want %q", results, c.results)
			}
		})
	}
}

func TestClaimDevkubeRunsNoCommand(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	ctx := t.Context()
	part := devkubePart(t, r, "api")

	if !r.f.ClaimWaits(ctx, &part) {
		t.Fatal("a claim with nothing read does not wait")
	}

	r.E.Flights().Wait()

	r.st.namespace = func(context.Context, string, string) (devkube.NamespaceState, error) {
		t.Error("the claim read the namespace")

		return devkube.NamespaceState{}, nil
	}
	noErr(t, os.Remove(filepath.Join(r.f.Dir(&part), "Makefile")))

	held, err := r.f.ClaimDevkube(ctx, &part)
	if err != nil || held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	if l, _ := r.f.leases.Holder(ctx, "kind-dev", "core"); l == nil || l.Part != part.ID {
		t.Fatalf("lease %+v, want the part's", l)
	}
}

// gatedSetup is Worktrees whose setup runs once gate closes.
type gatedSetup struct {
	Worktrees

	gate chan struct{}
}

func (s gatedSetup) CreateWorktree(ctx context.Context, repo, branch string) (dir, base string, behind int, err error) {
	<-s.gate

	return s.Worktrees.CreateWorktree(ctx, repo, branch)
}

// The host worktree is made with the runner's lock free, and the part keeps its lease until the claim after it.
func TestHostMadeOutsideTick(t *testing.T) {
	t.Parallel()

	r := hostRig(t)
	ctx := t.Context()
	ui := uiPart(t, r, "ui", "")
	fresh := r.st.worktrees.Worktree(partRepo, "T-1-devkube")

	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })

	t.Cleanup(release)

	r.st.worktrees = gatedSetup{r.st.worktrees, gate}

	r.f.ClaimWaits(ctx, &ui)
	r.E.Flights().Wait()

	held, err := r.f.ClaimDevkube(ctx, &ui)
	if err != nil || !held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	if !r.mu().TryLock() {
		t.Fatal("the runner lock is held while the host worktree is made")
	}

	waits := r.f.ClaimWaits(ctx, &ui)
	r.f.SettleDevkube(ctx)
	r.mu().Unlock()

	if l, _ := r.f.leases.Holder(ctx, "kind-dev", "core"); !waits || l == nil || len(r.f.DevDowns) != 0 {
		t.Fatalf("while the host is made: waits %v, lease %+v, downs %v", waits, l, r.f.DevDowns)
	}

	release()
	r.E.Flights().Wait()
	r.f.SettleDevkube(ctx)
	r.E.Flights().Wait()

	if r.f.ClaimWaits(ctx, &ui) {
		t.Fatal("the claim after the host is made reads again")
	}

	if held, err = r.f.ClaimDevkube(ctx, &ui); err != nil || held {
		t.Fatalf("claim after the host: held %v, %v", held, err)
	}

	if l, _ := r.f.leases.Holder(ctx, "kind-dev", "core"); l == nil || l.Host != fresh || !l.HostAdded {
		t.Fatalf("lease %+v, want the host %s added", l, fresh)
	}

	if _, serr := os.Stat(fresh); serr != nil {
		t.Fatalf("the host worktree: %v", serr)
	}
}

func TestStopChecksKeepsDevkubeLease(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	r.with(func(d *Deps) { d.Devkube = toolsConfig() })

	ctx := t.Context()
	part := devkubePart(t, r, "core")

	var told []string

	r.St.OnTell = func(_ context.Context, _, text string, _ bus.Topic) { told = append(told, text) }

	var (
		cut  atomic.Bool
		runs atomic.Int32
	)

	cut.Store(true)

	started := make(chan struct{}, 1)
	r.f.ExecDown = func(ctx context.Context, _ []string, _ io.Writer) error {
		runs.Add(1)

		if !cut.Load() {
			return nil
		}

		started <- struct{}{}

		<-ctx.Done()

		return ctx.Err()
	}

	held, err := r.claim(ctx, &part)
	if err != nil || held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	r.f.SettleDevkube(ctx)
	<-started

	resume := r.E.StopChecks(t.Context())

	r.E.Flights().Wait()
	r.f.SettleDevkube(ctx)

	if l, _ := r.f.leases.Holder(ctx, "kind-dev", "core"); l == nil || !r.f.DevDowns[part.ID] || runs.Load() != 1 {
		t.Fatalf("after the cut: lease %+v, down marked %v, %d runs", l, r.f.DevDowns[part.ID], runs.Load())
	}

	cut.Store(false)
	resume()
	r.f.SettleDevkube(ctx)
	r.E.Flights().Wait()

	if l, _ := r.f.leases.Holder(ctx, "kind-dev", "core"); l != nil || runs.Load() != 2 {
		t.Errorf("after resume: lease %+v, %d runs, want it freed by a second down", l, runs.Load())
	}

	if len(told) != 0 {
		t.Errorf("told %q, want no trouble reported", told)
	}
}

// A test step started while a research chat holds the namespace waits for it.
func TestClaimDevkubeWaitsForChat(t *testing.T) {
	t.Parallel()

	r := hostRig(t)
	ctx := t.Context()

	ui := uiPart(t, r, "ui", "")
	chatHostLease(t, r, &ui)

	held, err := r.claim(ctx, &ui)
	if err != nil || !held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	got, err := r.T.Get(ctx, ui.ID)
	noErr(t, err)

	if got.Waiting.Reason != tracker.WaitDevkube || !strings.Contains(got.Waiting.Ref, "T-1 (research chat) holds core") {
		t.Fatalf("waiting = %+v, want the queue behind the chat", got.Waiting)
	}

	_, err = r.f.leases.Release(ctx, "kind-dev", "core", "T-1", 0, map[string]string{"T-1": "parts"})
	noErr(t, err)

	if held, err = r.claim(ctx, &ui); err != nil || held {
		t.Fatalf("claim after release: held %v, %v", held, err)
	}
}

func TestDevkubeTargetHostSibling(t *testing.T) {
	t.Parallel()

	r := hostRig(t)
	ctx := t.Context()

	core := devkubePart(t, r, "core")
	coreWT := r.f.Dir(&core)
	ui := uiPart(t, r, "ui", "core")

	got, skip, err := r.f.DevkubeTarget(ctx, &ui)
	if err != nil || skip != "" || got.Host != coreWT || got.Added {
		t.Fatalf("target = %+v, skip %q, %v; want the sibling's worktree %s, not added", got, skip, err, coreWT)
	}

	missing := uiPart(t, r, "web", "nowhere")
	if _, skip, err = r.f.DevkubeTarget(ctx, &missing); err != nil || !strings.Contains(skip, "nowhere") {
		t.Fatalf("a host naming no part: skip %q, %v", skip, err)
	}

	plain := &tracker.Item{ID: core.ID, Kind: tracker.KindPart, Task: "T-1", Repo: "other/repo", Branch: "x"}
	if got, _, _ = r.f.DevkubeTarget(ctx, plain); got.Host != "" || got.Added {
		t.Fatalf("a repo without an entry got the host %+v", got)
	}
}

// The step's end stops the watch container, takes the host down with --tools, removes a host patrol made and reverts
// only the part's own worktree.
func TestCleanDevkubeHost(t *testing.T) {
	t.Parallel()

	r := hostRig(t)
	cmds := recordDown(r)
	ctx := t.Context()

	ui := uiPart(t, r, "ui", "")
	fresh := r.st.worktrees.Worktree(partRepo, "T-1-devkube")

	held, err := r.claim(ctx, &ui)
	if err != nil || held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	// the added host worktree has no Makefile of its own, so the fresh worktree takes the checkout's
	put(t, filepath.Join(fresh, "Makefile"), devkubeMakefile)
	noErr(t, r.f.leases.SetValues(ctx, "kind-dev", "core", "T-1", ui.ID, true, false, nil))

	list, err := r.f.leases.Status(ctx)
	noErr(t, err)

	cleanDown(ctx, r, &list[0])
	r.E.Flights().Wait()

	joined := strings.Join(*cmds, "\n")
	if !strings.Contains(joined, "docker rm -f ui-watch") {
		t.Errorf("the watch container is not removed:\n%s", joined)
	}

	if !strings.Contains(joined, "devkube-down") || !strings.Contains(joined, "DEVKUBE_VALUES="+toolsConfig().Values) ||
		!strings.Contains(joined, fresh) {
		t.Errorf("the host is not taken down with --tools in %s:\n%s", fresh, joined)
	}

	if (*cmds)[0] != "docker rm -f ui-watch" {
		t.Errorf("the container is not the first thing removed:\n%s", joined)
	}

	if _, serr := os.Stat(fresh); !os.IsNotExist(serr) {
		t.Errorf("the host worktree patrol made stays: %v", serr)
	}

	if l, _ := r.f.leases.Holder(ctx, "kind-dev", "core"); l != nil {
		t.Errorf("lease left behind: %+v", l)
	}
}

// A sibling part's worktree hosts the devkube and is never removed by the step's end.
func TestCleanDevkubeHostKeepsSibling(t *testing.T) {
	t.Parallel()

	r := hostRig(t)
	cmds := recordDown(r)
	ctx := t.Context()

	core := devkubePart(t, r, "core")
	coreWT := r.f.Dir(&core)
	ui := uiPart(t, r, "ui", "core")

	held, err := r.claim(ctx, &ui)
	if err != nil || held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	list, err := r.f.leases.Status(ctx)
	noErr(t, err)

	if list[0].Host != coreWT || list[0].HostAdded {
		t.Fatalf("lease %+v, want the sibling's worktree, not added", list[0])
	}

	cleanDown(ctx, r, &list[0])
	r.E.Flights().Wait()

	if _, serr := os.Stat(coreWT); serr != nil {
		t.Errorf("the sibling's worktree after the step: %v", serr)
	}

	if joined := strings.Join(*cmds, "\n"); !strings.Contains(joined, "devkube-down") || !strings.Contains(joined, coreWT) {
		t.Errorf("the host is not taken down in %s:\n%s", coreWT, joined)
	}
}

// releasedPart files a part whose worktree holds the devkube Makefile and whose test opens the released UI of the repo ui.
func releasedPart(t *testing.T, r *rig, ui string) tracker.Item {
	t.Helper()

	ids, err := r.T.FileParts(t.Context(), "T-1", "planner", []tracker.PartSpec{{Name: "api", Repo: partRepo, Branch: "T-1-api",
		Title: "Part api", Items: []string{"add api"}, DoneWhen: []string{"api exists"}, Size: tracker.SizeS,
		Test: []string{"the picker shows the secrets"}, UI: ui}})
	noErr(t, err)

	i := r.take(t, ids[0])
	put(t, filepath.Join(r.f.Dir(&i), "Makefile"), devkubeMakefile)

	return i
}

// A part with a released UI hosts the devkube in its own worktree; its claim makes the UI worktree anew, and the step's
// end removes that worktree and the watch container, also when the down fails, and keeps the part's own.
func TestDevkubeReleasedUI(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name string
		down error
	}{{"down", nil}, {"failed down", os.ErrPermission}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			r := hostRig(t)
			ctx := t.Context()
			part := releasedPart(t, r, partRepo)
			wt, uiDir := r.f.Dir(&part), r.st.worktrees.Worktree(partRepo, "T-1-devkube")

			_, _, _, err := r.st.worktrees.CreateWorktree(ctx, partRepo, "T-1-devkube")
			noErr(t, err)
			put(t, filepath.Join(uiDir, "left.txt"), "left\n")

			held, err := r.claim(ctx, &part)
			if err != nil || held {
				t.Fatalf("claim: held %v, %v", held, err)
			}

			l, _ := r.f.leases.Holder(ctx, "kind-dev", "core")
			if l == nil || l.Host != wt || l.HostAdded || l.UI != partRepo {
				t.Fatalf("lease %+v, want the part's own worktree %s as host and the UI repo", l, wt)
			}

			if _, serr := os.Stat(filepath.Join(uiDir, "a.txt")); serr != nil {
				t.Fatalf("the UI worktree after the claim: %v", serr)
			}

			if _, serr := os.Stat(filepath.Join(uiDir, "left.txt")); !os.IsNotExist(serr) {
				t.Errorf("the leftover UI worktree was kept: %v", serr)
			}

			noErr(t, r.f.leases.SetValues(ctx, "kind-dev", "core", "T-1", part.ID, true, false, nil))

			var cmds []string

			r.f.ExecDown = func(_ context.Context, argv []string, _ io.Writer) error {
				cmds = append(cmds, strings.Join(argv, " "))
				if argv[0] == "make" {
					return c.down
				}

				return nil
			}

			l, _ = r.f.leases.Holder(ctx, "kind-dev", "core")
			cleanDown(ctx, r, l)
			r.E.Flights().Wait()

			if len(cmds) != 2 || cmds[0] != "docker rm -f ui-watch" || !strings.Contains(cmds[1], wt) ||
				!strings.Contains(cmds[1], "DEVKUBE_VALUES="+toolsConfig().Values) {
				t.Errorf("down ran %q, want the watch container's removal and a down with --tools in %s", cmds, wt)
			}

			if _, serr := os.Stat(uiDir); !os.IsNotExist(serr) {
				t.Errorf("the UI worktree stays: %v", serr)
			}

			if _, serr := os.Stat(wt); serr != nil {
				t.Errorf("the part's own worktree after the step: %v", serr)
			}
		})
	}
}

// A released UI that kind.devkube.hosts does not put on the part's repo blocks the step.
func TestDevkubeReleasedUIBlocked(t *testing.T) {
	t.Parallel()

	r := hostRig(t)
	part := releasedPart(t, r, "grp/other")

	held, err := r.claim(t.Context(), &part)
	if err != nil || !held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	steps, err := r.T.AllSteps(t.Context(), part.ID)
	noErr(t, err)

	if len(steps) != 1 || steps[0].Result != tracker.ResBlocked {
		t.Fatalf("steps %+v, want one blocked", steps)
	}
}

// A leftover UI branch with own commits blocks the step and keeps them, even when its upstream has them.
func TestDevkubeReleasedUIAhead(t *testing.T) {
	t.Parallel()

	r := hostRig(t)
	ctx := t.Context()
	part := releasedPart(t, r, partRepo)

	uiDir, _, _, err := r.st.worktrees.CreateWorktree(ctx, partRepo, "T-1-devkube")
	noErr(t, err)
	put(t, filepath.Join(uiDir, "own.txt"), "own\n")

	for _, args := range [][]string{{"add", "own.txt"}, {"commit", "-m", "own"}, {"push", "-u", "origin", "T-1-devkube"}} {
		_, err = proc.Git(ctx, uiDir, args...)
		noErr(t, err)
	}

	tip, err := proc.Git(ctx, uiDir, "rev-parse", "HEAD")
	noErr(t, err)

	held, err := r.claim(ctx, &part)
	if err != nil || !held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	steps, err := r.T.AllSteps(ctx, part.ID)
	noErr(t, err)

	if len(steps) != 1 || steps[0].Result != tracker.ResBlocked || !strings.Contains(steps[0].Output.Report, "T-1-devkube") {
		t.Fatalf("steps %+v, want one blocked naming the branch", steps)
	}

	if got, gerr := proc.Git(ctx, uiDir, "rev-parse", "refs/heads/T-1-devkube"); gerr != nil || got != tip {
		t.Errorf("the branch is at %q (%v), want %s", got, gerr, tip)
	}

	if l, _ := r.f.leases.Holder(ctx, "kind-dev", "core"); l != nil {
		t.Errorf("lease left behind: %+v", l)
	}
}

// A host part's prompt names the UI build, the service to forward, the login and the shots dir, a released UI's with
// the part's own worktree; a plain part's still bans the browser.
func TestDevkubePromptHost(t *testing.T) {
	t.Parallel()

	r := hostRig(t)
	ui := uiPart(t, r, "ui", "")
	wt := r.f.Dir(&ui)

	prompt, err := r.f.DevkubePrompt(t.Context(), &ui, wt)
	noErr(t, err)

	wantPrompt(t, prompt, "devkube ui-up "+wt, "service ui port 80", "dev@example.org",
		filepath.Join(r.E.ItemDir(ui.ID), "steps"), "namespace core")

	if strings.Contains(prompt, "or browser") {
		t.Errorf("a host part is told to use no browser:\n%s", prompt)
	}

	api := releasedPart(t, r, partRepo)
	wt = r.f.Dir(&api)

	prompt, err = r.f.DevkubePrompt(t.Context(), &api, wt)
	noErr(t, err)

	wantPrompt(t, prompt, "devkube ui-up "+wt, "service ui port 80", filepath.Join(r.E.ItemDir(api.ID), "steps"),
		r.st.worktrees.Worktree(partRepo, "T-1-devkube"))

	if strings.Contains(prompt, "or browser") {
		t.Errorf("a part with a released UI is told to use no browser:\n%s", prompt)
	}

	plain := devkubeRig(t)
	part := devkubePart(t, plain, "api")

	prompt, err = plain.f.DevkubePrompt(t.Context(), &part, plain.f.Dir(&part))
	noErr(t, err)

	wantPrompt(t, prompt, "No kubectl, helm, docker or browser")

	if strings.Contains(prompt, "ui-up") {
		t.Errorf("a plain part is told to run ui-up:\n%s", prompt)
	}
}

// The prompt after a claim takes the claim's read; with none kept, as after a restart, it reads the Makefile and the
// worktree's changes.
func TestDevkubePromptAfterClaimRunsNoMake(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	ctx := t.Context()
	part := devkubePart(t, r, "api")
	wt := r.f.Dir(&part)
	makefile := filepath.Join(wt, "Makefile")

	restarted, err := r.f.DevkubePrompt(ctx, &part, wt)
	noErr(t, err)

	held, err := r.claim(ctx, &part)
	if err != nil || held {
		t.Fatalf("claim: held %v, %v", held, err)
	}

	noErr(t, os.Remove(makefile))
	noErr(t, os.WriteFile(filepath.Join(wt, "late.txt"), []byte("x"), 0o600))

	claimed, err := r.f.DevkubePrompt(ctx, &part, wt)
	noErr(t, err)

	wantPrompt(t, claimed, "Files the branch changes: Makefile")

	if strings.Contains(claimed, "late.txt") {
		t.Errorf("the prompt after a claim reads the worktree again:\n%s", claimed)
	}

	// with no claim read kept, the prompt reads the changes itself
	again, err := r.f.DevkubePrompt(ctx, &part, wt)
	noErr(t, err)
	wantPrompt(t, again, "late.txt")

	want, _, _ := strings.Cut(restarted, "\n")
	if got, _, _ := strings.Cut(claimed, "\n"); got != want {
		t.Errorf("the prompt after a claim opens %q, want the line read from the Makefile %q", got, want)
	}

	wantPrompt(t, restarted, "Service api,", "namespace core", "context kind-dev")
}

// A test step's browser REPL starts in the item's steps dir.
func TestBrowserDirTest(t *testing.T) {
	t.Parallel()

	r := devkubeRig(t)
	part := devkubePart(t, r, "api")

	want := filepath.Join(r.E.ItemDir(part.ID), "steps")
	if got := r.E.BrowserDir(&tracker.Step{Item: part.ID, Step: tracker.StepTest}); got != want {
		t.Errorf("browserDir of a test step = %q, want %q", got, want)
	}

	if info, err := os.Stat(want); err != nil || !info.IsDir() {
		t.Errorf("the steps dir is not made: %v", err)
	}

	if got := r.E.BrowserDir(&tracker.Step{Item: part.ID, Step: tracker.StepReview}); got != "" {
		t.Errorf("browserDir of a review step = %q, want none", got)
	}
}
