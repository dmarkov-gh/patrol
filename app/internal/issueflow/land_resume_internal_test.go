package issueflow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"patrol/internal/contract"
	"patrol/internal/flow"
	"patrol/internal/issueflow/land"
	"patrol/internal/tracker"
)

type landKill struct {
	point        string
	local, moved bool
	reload       bool // an app/ change with a nit, answered Land and reload
	deputy       bool // a change with a script too, which the deputy answers on its own verdict
}

// change is the files the killed land commits and the answer its ask gets.
func (c landKill) change() (files []string, answer string) {
	files, answer = []string{"docs/one.md"}, "Land"
	if c.reload {
		files, answer = []string{"app/one.txt"}, flow.KeyLandReload
	}

	if c.deputy {
		files = append(files, judgedFile)
	}

	return files, answer
}

func TestResumeLandingLocalMovedSendsBack(t *testing.T) {
	t.Parallel()

	r, f, root := newRunner(t)
	id, _, local, _ := killedLand(t, r, root, landKill{point: "land-forwarded", local: true, moved: true, reload: true})

	put(t, filepath.Join(local, "claude", "a.md"), "theirs\n")
	git(t, local, "commit", "-q", "-a", "-m", "theirs")
	head := git(t, local, "rev-parse", "HEAD")

	var atCoder []string

	f.answers["coder"] = func(string) (answer, func()) {
		return answer{Result: tracker.ResDone, Subject: "Fix"}, func() {
			atCoder = append(atCoder, git(t, local, "rev-parse", "HEAD"))
			proposeLocal(t, r, id, "claude/a.md", "mine\n")
		}
	}
	clean := cleanReview(contract.ModeIssue)
	f.answers[tracker.RoleReviewer] = ans(contract.VerdictApprove, &clean)
	heard := heardChanges(r)

	reloadLand(t, r)
	r.land.ClearDelay(id)

	if held := resumeNow(t, r); slices.Contains(held, id) {
		t.Fatalf("a sent back issue is held from the tick: %v", held)
	}

	if _, ok, lerr := r.t.LandIntent(t.Context(), id); lerr != nil || !ok {
		t.Fatalf("the intent is gone: %v", lerr)
	}

	ticks(t, r, 6)

	if len(atCoder) != 1 || atCoder[0] != head || git(t, local, "rev-parse", "HEAD") != head {
		t.Fatalf("local/ at the coder runs %q, want one run on %s and no commit before the ask", atCoder, head)
	}

	asks, err := r.t.Asks(t.Context(), id)
	noErr(t, err)

	_, err = r.t.Answer(t.Context(), asks[len(asks)-1].ID, "Land", "")
	noErr(t, err)
	ticks(t, r, 6)

	if got := stateOf(t, r, id); got != tracker.StateDone {
		t.Fatalf("#%d %s after the second land, want done", id, got)
	}

	if calls := heard.all(); len(calls) != 1 || !slices.Contains(calls[0], "app/one.txt") {
		t.Fatalf("mainChanged heard %q, want once with the file landed before the restart", calls)
	}
}

func TestResumeLandingLocalDirtyWaits(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id, _, local, _ := killedLand(t, r, root, landKill{point: "land-forwarded", local: true, moved: true})

	put(t, filepath.Join(local, "claude", "a.md"), "dirty\n")
	reloadLand(t, r)

	for range 2 {
		r.land.ClearDelay(id)

		if held := resumeNow(t, r); !slices.Contains(held, id) || !r.land.Delayed(id) {
			t.Fatalf("held %v, delayed %t, want the issue held and delayed", held, r.land.Delayed(id))
		}
	}

	comments, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	notes := 0

	for _, c := range comments {
		if strings.Contains(c.Body, localPrefix+"claude/a.md") {
			notes++
		}
	}

	if notes != 1 {
		t.Fatalf("%d notes name the dirty file, want one: %+v", notes, comments)
	}
}

func TestResumeLandingKeepsReload(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]landKill{
		"the user's Land":                  {point: "land-forwarded", local: true, moved: true, reload: true},
		"the user's Land, all of it moved": {point: "land-local", local: true, moved: true, reload: true},
		"the deputy's Land":                {point: "land-forwarded", moved: true, reload: true, deputy: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			id, base, _, _ := killedLand(t, r, root, c)
			tip := git(t, root, "rev-parse", "main")

			var reloads []bool

			stub(r).mainChanged = func(_ context.Context, _ int64, _ []string, reload bool) { reloads = append(reloads, reload) }

			reloadLand(t, r)
			r.land.ClearDelay(id)
			resumeNow(t, r)
			wantResumedLand(t, r, root, id, base, tip)

			if !slices.Equal(reloads, []bool{true}) {
				t.Fatalf("mainChanged reload flags %v, want one true", reloads)
			}

			comments, err := r.t.Comments(t.Context(), id)
			noErr(t, err)

			if !slices.ContainsFunc(comments, func(c tracker.Comment) bool { return c.Kind == tracker.CmtLeftAsIs }) {
				t.Fatalf("the land's notes are lost: %+v", comments)
			}
		})
	}
}

func TestResumeLandedFilesMainPhase(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	local := localRepo(t, r, root, map[string]string{"claude/a.md": "old\n"})
	noErr(t, os.MkdirAll(r.ItemDir(7), 0o755))
	noErr(t, r.land.NoteLocalLanded(7, git(t, local, "rev-parse", "--short", "HEAD")))

	files, err := r.land.LandedFiles(t.Context(), tracker.LandIntent{Item: 7, Phase: tracker.LandPhaseMain}, nil)
	noErr(t, err)

	if want := []string{localPrefix + "claude/a.md"}; !slices.Equal(files, want) {
		t.Fatalf("landed files %q, want %q", files, want)
	}
}

func resumeNow(t *testing.T, r *Runner) []int64 {
	t.Helper()

	r.mu.Lock()
	defer r.mu.Unlock()

	return r.land.Resume(t.Context())
}

func TestDirectLandResumesAfterKill(t *testing.T) {
	t.Parallel()

	cases := map[string]landKill{
		"before main moved":         {point: "land-forward"},
		"main moved":                {point: "land-forwarded", moved: true},
		"main moved, local pending": {point: "land-forwarded", local: true, moved: true},
		"local committed":           {point: "land-local", local: true, moved: true},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			heard := heardChanges(r)
			said := sayings(r)
			id, base, local, localBase := killedLand(t, r, root, c)

			tip := ""
			if c.moved {
				tip = git(t, root, "rev-parse", "main")
			}

			reloadLand(t, r)
			r.land.ClearDelay(id)
			ticks(t, r, 4)

			wantResumedLand(t, r, root, id, base, tip)

			if c.local {
				if got := git(t, local, "rev-list", "--count", localBase+"..HEAD"); got != "1" {
					t.Fatalf("local/ gained %s commits, want one", got)
				}

				if got := git(t, local, "log", "-1", "--format=%s"); got != git(t, root, "log", "-1", "--format=%s", "main") {
					t.Fatalf("local/ head %q, want the land subject", got)
				}
			}

			if lines := said(); slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, land.ErrStale.Error()) }) {
				t.Fatalf("the board told a stale land:\n%s", strings.Join(lines, "\n"))
			}

			want := []string{"docs/one.md"}
			if c.local {
				want = append(want, localPrefix+"claude/a.md")
			}

			if calls := heard.all(); len(calls) != 1 || !slices.Equal(calls[0], want) {
				t.Fatalf("mainChanged heard %q, want once with %q", calls, want)
			}
		})
	}
}

// killedLand runs an issue's direct land to the kill at c's point and returns the issue, main's head before it, the
// live local/ repo and its head before it.
func killedLand(t *testing.T, r *Runner, root string, c landKill) (id int64, base, local, localBase string) {
	t.Helper()

	ctx := t.Context()

	soloLands(r)

	if c.local {
		local = localRepo(t, r, root, map[string]string{"claude/a.md": "old\n"})
		localBase = git(t, local, "rev-parse", "HEAD")
	}

	id = takeLane(t, r)
	noErr(t, r.recordLocalBase(ctx, id))

	files, answer := c.change()
	commitLane(t, r, id, files...)

	if c.local {
		proposeLocal(t, r, id, "claude/a.md", "new\n")
	}

	c.review(t, r, id)

	base = git(t, root, "rev-parse", "main")

	faultAt(r, c.point, 1)
	ticks(t, r, 3)

	if c.local || c.deputy {
		asks, err := r.t.Asks(ctx, id)
		if err != nil || len(asks) != 1 {
			t.Fatalf("the change did not ask: %v %v", asks, err)
		}

		if c.deputy {
			noErr(t, r.t.SetDeputyLevel(ctx, 2))
			verdicts := deputyPassed(t, r, id, asks[0].ID)
			verdicts[0].Key = answer
			noErr(t, r.AnswerDeputy(hostCtx(t, r), asks[0].ID, answer, "", verdicts))
		} else {
			_, err = r.t.Answer(ctx, asks[0].ID, answer, "")
			noErr(t, err)
		}

		ticks(t, r, 2)
	}

	if _, ok, err := r.t.LandIntent(ctx, id); err != nil || !ok || stateOf(t, r, id) != tracker.StateWorking {
		t.Fatalf("after the kill: intent stored %t (%v), #%d %s; want it stored and the issue unrecorded", ok, err, id,
			stateOf(t, r, id))
	}

	if moved := git(t, root, "rev-parse", "main") != base; moved != c.moved {
		t.Fatalf("main moved %t at the kill, want %t", moved, c.moved)
	}

	return id, base, local, localBase
}

// review ends the issue's code and review rounds, a reload kill's with a later review holding one nit.
func (c landKill) review(t *testing.T, r *Runner, id int64) {
	t.Helper()
	reviewClean(t, r, id)

	if !c.reload {
		return
	}

	_, tree, err := r.state(t.Context(), id)
	noErr(t, err)
	endRound(t, r, id, tracker.StepReview, tracker.RoleReviewer, tracker.ResFindings, tree,
		&tracker.Output{Findings: []contract.Finding{{Severity: contract.SeverityNit, Text: "a nit"}}})
}

// wantResumedLand fails unless the issue is done as main's one new commit over base, tip unless "", with no intent left.
func wantResumedLand(t *testing.T, r *Runner, root string, id int64, base, tip string) {
	t.Helper()

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	head := git(t, root, "rev-parse", "main")

	switch {
	case i.State != tracker.StateDone:
		t.Fatalf("#%d %s after the restart, want done", id, i.State)
	case git(t, root, "rev-list", "--count", base+"..main") != "1":
		t.Fatalf("main gained %s commits, want the issue's one", git(t, root, "rev-list", "--count", base+"..main"))
	case tip != "" && head != tip || git(t, root, "rev-parse", i.SHA) != head:
		t.Fatalf("#%d recorded as %s, main at %s, want both the commit the kill left on main %q", id, i.SHA, head, tip)
	}

	if lis, lerr := r.t.LandIntents(t.Context()); lerr != nil || len(lis) != 0 {
		t.Fatalf("land intents %+v %v, want none", lis, lerr)
	}
}

// sayings records the board's lines.
func sayings(r *Runner) func() []string {
	var (
		mu    sync.Mutex
		lines []string
	)

	stub(r).say = func(format string, args ...any) {
		mu.Lock()
		defer mu.Unlock()

		lines = append(lines, fmt.Sprintf(format, args...))
	}

	return func() []string {
		mu.Lock()
		defer mu.Unlock()

		return slices.Clone(lines)
	}
}
