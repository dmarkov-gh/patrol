package patrol

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/dispatch"
	"patrol/internal/gitlab"
	"patrol/internal/mrwatch"
	"patrol/internal/release"
	"patrol/internal/scheduler"
	"patrol/internal/tracker"
)

// rebaseGL is a GitLab whose rebase of an MR moves its head, or fails for the MRs of refuse.
type rebaseGL struct {
	mu     sync.Mutex
	refuse map[string]bool
	done   map[string]bool
	asked  []string
}

func (g *rebaseGL) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec := httptest.NewRecorder()
	_, iid, _ := strings.Cut(r.URL.Path, "/merge_requests/")
	iid, action, _ := strings.Cut(iid, "/")

	if r.Method == http.MethodPut && action == "rebase" {
		g.asked = append(g.asked, iid)
		g.done[iid] = true
		_, _ = rec.WriteString(`{}`)

		return rec.Result(), nil
	}

	sha, merr := "a1", ""

	switch {
	case !g.done[iid]:
	case g.refuse[iid]:
		merr = "conflicts"
	default:
		sha = "a2"
	}

	// What GitLab knows of these MRs and the board does not yet.
	status, extra := "need_rebase", ""

	switch iid {
	case "12":
		extra = `,"draft":true`
	case "13":
		extra = `,"head_pipeline":{"status":"running"}`
	case "14":
		status = "mergeable"
	}

	fmt.Fprintf(rec, `{"state":"opened","detailed_merge_status":%q,"sha":%q,"merge_error":%q%s}`, status, sha, merr, extra)

	return rec.Result(), nil
}

// rebased are the MRs asked to rebase since the last call, sorted.
func (g *rebaseGL) rebased() []string {
	g.mu.Lock()
	defer g.mu.Unlock()

	out := slices.Sorted(slices.Values(g.asked))
	g.asked, g.done = nil, map[string]bool{}

	return out
}

func autoRebaseURL(iid string) string { return "https://gl.test/g/x/-/merge_requests/" + iid }

// autoRebasePatrol has a task DEMO-1 with a part an agent works on (MR 7) and one with a pending rebase (MR 8), and a
// stopped task DEMO-2.
func autoRebasePatrol(t *testing.T, gl *rebaseGL) *Patrol {
	t.Helper()

	p, ctx := designPatrol(t), t.Context()
	p.paths.Local = t.TempDir()
	p.sched = scheduler.New(ctx)
	p.cfg.Jobs = map[string]JobConfig{dispatch.JobAutoRebase: {Every: time.Hour, Timeout: time.Minute}}

	cfg := &gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}, Parallel: 2}
	client := gitlab.NewWithHTTP(cfg, &http.Client{Transport: gl})
	p.gitlab = client
	watcher := mrwatch.New(p.paths, p.cards, client, nil, p.db)
	p.release = release.New(p.cfg.releaseConfig(), releaseHost{p}, p.kube, p.paths, p.cards, p.tasks, p.sessions, client,
		watcher, p.rollouts)

	ids, err := p.tracker.FileParts(ctx, "DEMO-1", "user",
		[]tracker.PartSpec{partSpec("api", "Add the API"), partSpec("web", "Add the page")})
	if err != nil {
		t.Fatal(err)
	}

	for i, iid := range []string{"7", "8"} {
		if err = p.tracker.SetMR(ctx, ids[i], "user", autoRebaseURL(iid)); err != nil {
			t.Fatal(err)
		}
	}

	if err = p.tracker.SetState(ctx, ids[0], tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	if _, err = p.tracker.StartStep(ctx, ids[0], tracker.StepCode, tracker.RoleCoder, tracker.Tier{}); err != nil {
		t.Fatal(err)
	}

	if _, err = p.db.ExecContext(ctx, `INSERT INTO worktree_rebase (repo, branch) VALUES ('svc/api', 'DEMO-1-web')`); err != nil {
		t.Fatal(err)
	}

	if _, err = p.db.ExecContext(ctx, `INSERT INTO task (key, run) VALUES ('DEMO-2', ?)`, tracker.RunStop); err != nil {
		t.Fatal(err)
	}

	return p
}

func TestAutoRebase(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		gl := &rebaseGL{refuse: map[string]bool{"9": true}, done: map[string]bool{}}
		p, ctx := autoRebasePatrol(t, gl), t.Context()
		entries := filepath.Join(p.paths.Local, "repositories.yaml")

		write := func(text string) {
			if err := os.WriteFile(entries, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		running := "running"
		mr := func(iid string, change func(*mrwatch.MROut)) mrwatch.MROut {
			m := mrwatch.MROut{URL: autoRebaseURL(iid), Key: "DEMO-1", Repo: "svc/api", Rebase: true, SHA: "a1"}
			if change != nil {
				change(&m)
			}

			return m
		}
		publish := func(head string) {
			mrs := []mrwatch.MROut{
				mr("1", func(m *mrwatch.MROut) { m.Approvals = 1 }),
				mr("2", func(m *mrwatch.MROut) { m.Draft = true }),
				mr("3", func(m *mrwatch.MROut) { m.Pipeline = &running }),
				mr("4", func(m *mrwatch.MROut) { m.Rebase = false }),
				mr("5", func(m *mrwatch.MROut) { m.Key = "" }),
				mr("6", func(m *mrwatch.MROut) { m.Repo = "svc/off" }),
				mr("7", nil),
				mr("8", nil),
				mr("9", func(m *mrwatch.MROut) { m.SHA = head }),
				mr("10", func(m *mrwatch.MROut) { m.Key = "DEMO-2" }),
				mr("11", func(m *mrwatch.MROut) { m.Repo = "" }),
				mr("12", nil),
				mr("13", nil),
				mr("14", nil),
			}

			p.board.Update(func(b *dashboard.Board) { b.MRs = mrs })
		}
		run := func(step string, want ...string) {
			t.Helper()

			err := p.autoRebase(ctx)
			p.inflight.Wait()

			if got := gl.rebased(); !slices.Equal(got, want) {
				t.Errorf("%s: rebased %v (%v), want %v", step, got, err, want)
			}
		}

		publish("a1")
		write("svc/off: [broken\n")
		run("broken entries file")
		write("svc/off:\n  no_rebase: true\n")
		run("first sight")
		time.Sleep(time.Hour)
		run("a period later", "1", "9")
		run("within the period")
		time.Sleep(time.Hour)
		run("refused head", "1")

		if at, _, err := p.markTime(ctx, autoRebaseMark(autoRebaseURL("9"))); err != nil || time.Since(at) > time.Minute {
			t.Errorf("refused head mark at %v (%v), want now", at, err)
		}

		time.Sleep(time.Hour)
		publish("b1")
		run("new head", "1", "9")
	})
}

func TestRebaseFailedAfterPushRetriesCode(t *testing.T) {
	t.Parallel()

	p, part := rebaseMRPart(t)
	ctx := t.Context()
	p.sched = scheduler.New(ctx)

	for range 2 {
		held, err := p.RebaseFailed(ctx, rebaseMR, "Rebase failed: conflicts")
		if !held || err != nil {
			t.Fatalf("RebaseFailed = %v, %v; want true, nil", held, err)
		}

		wantRebaseBrief(t, p, part)
		p.rebasePushed(ctx, "DEMO-1", "svc/api", "DEMO-1-api", false)
	}
}
