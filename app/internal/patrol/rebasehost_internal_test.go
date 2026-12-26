package patrol

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"patrol/internal/dispatch"
	"patrol/internal/gitlab"
	"patrol/internal/mrwatch"
	"patrol/internal/release"
	"patrol/internal/scheduler"
)

// rebaseGL is a GitLab whose rebase of an MR moves its head, or fails for the MRs of refuse.
type rebaseGL struct {
	mu     sync.Mutex
	refuse map[string]bool
	done   map[string]bool
}

func (g *rebaseGL) RoundTrip(r *http.Request) (*http.Response, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	rec := httptest.NewRecorder()
	_, iid, _ := strings.Cut(r.URL.Path, "/merge_requests/")
	iid, action, _ := strings.Cut(iid, "/")

	if r.Method == http.MethodPut && action == "rebase" {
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

func TestRebaseHost(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		gl := &rebaseGL{refuse: map[string]bool{"9": true}, done: map[string]bool{}}
		p, ctx := designPatrol(t), t.Context()
		p.paths.Local = t.TempDir()
		p.sched = scheduler.New(ctx)

		client := gitlab.NewWithHTTP(&gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}, Parallel: 2},
			&http.Client{Transport: gl})
		p.gitlab = client
		p.release = release.New(p.cfg.releaseConfig(), releaseHost{p}, p.kube, p.paths, p.cards, p.tasks, p.sessions, client,
			mrwatch.New(p.paths, p.cards, client, nil, p.db), p.rollouts)

		mrURL := func(iid string) string { return "https://gl.test/g/x/-/merge_requests/" + iid }

		for iid, want := range map[string]struct {
			draft, running, rebasable bool
		}{"1": {rebasable: true}, "12": {draft: true, rebasable: true}, "13": {running: true, rebasable: true}, "14": {}} {
			mr, why, err := p.FreshMR(ctx, mrURL(iid))
			if err != nil || mr.Draft != want.draft || mr.CIRunning() != want.running || (why == "") != want.rebasable {
				t.Errorf("MR %s: %+v, why %q, %v; want %+v", iid, mr, why, err, want)
			}
		}

		for iid, want := range map[string]bool{"1": false, "9": true} {
			if got := p.RebaseMR(ctx, mrURL(iid)); got != want {
				t.Errorf("MR %s refused %v, want %v", iid, got, want)
			}
		}

		noErr(t, p.releaseCommand(ctx, dispatch.CmdRebase, []string{mrURL("2")}))

		rows := eventRows(t, p, `SELECT actor || ' ' || text FROM event WHERE text LIKE 'rebased %' ORDER BY seq`)
		if len(rows) != 2 ||
			!strings.HasPrefix(rows[0], patrolName+" ") || !strings.Contains(rows[0], mrwatch.NameOf(mrURL("1"))) ||
			!strings.HasPrefix(rows[1], userName+" ") || !strings.Contains(rows[1], mrwatch.NameOf(mrURL("2"))) {
			t.Errorf("rebase journal = %q, want the job's by %s, then the command's by %s", rows, patrolName, userName)
		}

		if off, err := p.NoRebase("svc/api"); off || err != nil {
			t.Errorf("NoRebase with no entry = %v, %v", off, err)
		}

		write := func(text string) {
			if err := os.WriteFile(filepath.Join(p.paths.Local, "repositories.yaml"), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		write("svc/off:\n  no_rebase: true\n")

		if off, err := p.NoRebase("svc/off"); !off || err != nil {
			t.Errorf("NoRebase with no_rebase = %v, %v", off, err)
		}

		write("svc/off: [broken\n")

		if _, err := p.NoRebase("svc/api"); err == nil {
			t.Error("NoRebase with a broken entries file returned no error")
		}
	})
}
