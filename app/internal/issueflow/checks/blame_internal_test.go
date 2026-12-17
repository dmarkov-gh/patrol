package checks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/engine"
	"patrol/internal/tracker"
)

// earlyFail is go test's output of one failed test in an early package.
const earlyFail = "--- FAIL: TestEarly (0.01s)\n    early_test.go:9: boom\nFAIL\tpatrol/internal/cli\t0.4s\n" +
	"ok  \tpatrol/internal/web\t(cached)\n"

// blameRunner fakes the reruns blame makes: lane and main are their exit codes; it counts the runs on main.
func blameRunner(t *testing.T, lane, main int) (*Checks, *tracker.Item, *int) {
	t.Helper()

	r, _, _ := newChecks(t)
	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "a change"})
	noErr(t, err)

	i, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	mains := 0
	r.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		want := []string{"test", "-trimpath", "-tags=preview", "-count=1", "-timeout", goTestTimeout, "-run", "^(TestEarly)$", "patrol/internal/cli"}
		if !slices.Equal(argv[3:], want) {
			t.Errorf("rerun argv %q", argv)
		}

		if strings.Contains(argv[2], filepath.Join("issues", "main")) {
			mains++

			if main != 0 {
				fmt.Fprint(out, earlyFail)
			}

			return main, nil
		}

		return lane, nil
	}

	return r, &i, &mains
}

// goneOnMain is go test's output for a package main does not have.
const goneOnMain = "# patrol/internal/gone\nstat gone: directory not found\nFAIL\tpatrol/internal/gone [setup failed]\nFAIL\n"

func goFail(pkg, test string) string {
	return "--- FAIL: " + test + " (0.01s)\n    x_test.go:9: " + test + " broke\nFAIL\t" + pkg + "\t0.4s\n"
}

// mainReruns fails every rerun on the branch; on main a package prints its output and fails, one without passes.
func mainReruns(r *Checks, outs map[string]string, ran *[]string) {
	r.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		if !strings.Contains(argv[2], filepath.Join("issues", "main")) {
			return 1, nil
		}

		pkg := argv[len(argv)-1]
		*ran = append(*ran, pkg)

		if outs[pkg] == "" {
			return 0, nil
		}

		fmt.Fprint(out, outs[pkg])

		return 1, nil
	}
}

func TestBlameIgnoresPackageMissingOnMain(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 1, 0)

	var ran []string

	mainReruns(r, map[string]string{"patrol/internal/gone": goneOnMain}, &ran)

	end := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID),
		[]string{goFail("patrol/internal/gone", "TestGone") + goFail("patrol/internal/cli", "TestGreen")}, nil, &end)

	if !reflect.DeepEqual(end, failedEnd()) || !slices.Equal(ran, []string{"patrol/internal/gone", "patrol/internal/cli"}) {
		t.Errorf("end %+v, ran on main %q", end, ran)
	}

	requireOnlyTheChange(t, r)
}

func TestBlameNamesOnlyMainFailures(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 1, 0)

	var ran []string

	mainReruns(r, map[string]string{
		"patrol/internal/gone": goneOnMain,
		"patrol/internal/web":  goFail("patrol/internal/web", "TestRed"),
	}, &ran)

	end := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{goFail("patrol/internal/gone", "TestGone") +
		goFail("patrol/internal/web", "TestRed") + goFail("patrol/internal/cli", "TestGreen")}, nil, &end)

	title := mainRedTitle + "TestRed"
	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change", title}) {
		t.Fatalf("open issues %q", titles)
	}

	body := issueBody(t, r, title)
	mustContain(t, "body", body, "TestRed broke", "The failed run is this issue's.")
	mustContain(t, "report", end.Output.Report, "TestRed")

	for _, other := range []string{"TestGone", "TestGreen"} {
		if strings.Contains(body+end.Output.Report, other) {
			t.Errorf("%s is named: report %q, body %q", other, end.Output.Report, body)
		}
	}

	refs, err := r.issueRefs(t.Context())
	noErr(t, err)

	if !slices.ContainsFunc(refs, func(o issueRef) bool { return slices.Equal(o.mainRed, []string{"TestRed"}) }) {
		t.Errorf("issues %+v, want MainRed TestRed alone", refs)
	}
}

func requireOnlyTheChange(t *testing.T, r *Checks) {
	t.Helper()

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change"}) {
		t.Errorf("open issues %q", titles)
	}
}

// blameAndFile runs blame and files the flaky tests it returns.
func blameAndFile(t *testing.T, r *Checks, i *tracker.Item, wt string, outs []string, events []byte, end *tracker.End) {
	t.Helper()

	tree := r.readTree(t.Context(), wt)

	if found, _ := r.blame(t.Context(), i, wt, outs, events, end); found != nil {
		r.fileFound(t.Context(), i.ID, tree, time.Now(), nil, []*flakyFound{found})
	}
}

// checkAndFile runs checkRun1 and files the flaky tests it returns.
func checkAndFile(t *testing.T, r *Checks, i *tracker.Item, wt string, cmds []Cmd) tracker.End {
	t.Helper()

	tree := r.readTree(t.Context(), wt)
	end, found, _ := r.checkRun1(t.Context(), i, wt, cmds, time.Minute)
	r.fileFound(t.Context(), i.ID, tree, time.Now(), end.Output.Runs, found)

	return end
}

func failedEnd() tracker.End {
	return tracker.End{Result: tracker.ResFailed, Output: tracker.Output{Log: "the log", Report: "failed: make check-app"}}
}

func issueTitles(t *testing.T, r *Checks) []string {
	t.Helper()

	refs, err := r.issueRefs(t.Context())
	noErr(t, err)

	titles := make([]string, 0, len(refs))

	for k := range refs {
		if refs[k].open {
			titles = append(titles, refs[k].title)
		}
	}

	return titles
}

func TestBlameFlakyTestPasses(t *testing.T) {
	t.Parallel()

	r, i, mains := blameRunner(t, 0, 1)

	end := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{earlyFail}, nil, &end)

	if end.Result != tracker.ResPassed || !slices.Equal(end.Output.Flaky, []string{"TestEarly"}) || *mains != 0 {
		t.Fatalf("flaky end %+v, %d runs on main", end, *mains)
	}

	end = failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{earlyFail}, nil, &end)

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change", "Make TestEarly stable under load"}) {
		t.Errorf("open issues %q", titles)
	}
}

// settledIssue files an issue with the title and moves it to state.
func settledIssue(t *testing.T, r *Checks, title string, state tracker.State) int64 {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginSteward, Title: title})
	noErr(t, err)

	if state == tracker.StateMerged {
		into, ierr := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginSteward, Title: "the survivor"})
		noErr(t, ierr)
		noErr(t, r.t.Merge(t.Context(), id, into, tracker.RolePatrol))

		return id
	}

	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, state, tracker.Waiting{}))

	return id
}

// issueBody is the body of the newest issue titled title.
func issueBody(t *testing.T, r *Checks, title string) string {
	t.Helper()

	list, err := r.t.List(t.Context(), tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}})
	noErr(t, err)

	var newest int64

	for k := range list {
		if list[k].Title == title {
			newest = max(newest, list[k].ID)
		}
	}

	if newest == 0 {
		t.Fatalf("no issue titled %q", title)
	}

	i, err := r.t.Get(t.Context(), newest)
	noErr(t, err)

	return i.Body
}

func TestBlameFlakyAfterSettledIssueFilesAgain(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)
	old := settledIssue(t, r, "Make TestEarly stable under load", tracker.StateWontfix)

	end := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{earlyFail}, nil, &end)

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change", "Make TestEarly stable under load"}) {
		t.Fatalf("open issues %q", titles)
	}

	mustContain(t, "body", issueBody(t, r, "Make TestEarly stable under load"), fmt.Sprintf("#%d", old))
}

func TestBlameFlakyBodyHoldsFailureLines(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)

	end := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{earlyFail}, nil, &end)

	body := issueBody(t, r, "Make TestEarly stable under load")
	mustContain(t, "body", body, "TestEarly of package `patrol/internal/cli` failed in", "--- FAIL: TestEarly",
		"early_test.go:9: boom")

	if strings.Contains(body, "patrol/internal/web") {
		t.Errorf("body holds another package's line: %q", body)
	}

	const excerpt = "```\n--- FAIL: TestEarly (0.01s)\n    early_test.go:9: boom\n```"

	r, i, _ = blameRunner(t, 0, 1)
	r.fileFlaky(t.Context(), i.ID, checkedTree{}, flakyOf(earlyFail, nil, "TestEarly"), "the load")

	want := excerpt + "\n\n" + checkedTree{}.line() + "\n\nthe load"
	if body = issueBody(t, r, "Make TestEarly stable under load"); !strings.HasSuffix(body, want) {
		t.Errorf("body with load: %q", body)
	}
}

// checkedLane adds item id's worktree at the root's HEAD and gives that commit.
func checkedLane(t *testing.T, r *Checks, id int64) (wt, head string) {
	t.Helper()

	wt = worktree(r, id)
	git(t, r.paths.Root, "worktree", "add", "-q", "--detach", wt, "HEAD")

	return wt, git(t, wt, "rev-parse", "HEAD")
}

func TestBlameFlakyBodyNamesCheckedTree(t *testing.T) {
	t.Parallel()

	const title = "Make TestEarly stable under load"

	r, i, _ := blameRunner(t, 0, 0)
	wt, head := checkedLane(t, r, i.ID)

	end := failedEnd()
	blameAndFile(t, r, i, wt, []string{earlyFail}, nil, &end)

	body := issueBody(t, r, title)
	mustContain(t, "clean body", body, "\n\nChecked HEAD: "+head+".\n\n")
	mustNotContain(t, "clean body", body, "uncommitted", "The whole output")

	r, i, _ = blameRunner(t, 0, 0)
	r.fileFlaky(t.Context(), i.ID, r.readTree(t.Context(), filepath.Join(t.TempDir(), "gone")),
		flakyOf(earlyFail, nil, "TestEarly"), "")
	mustContain(t, "unread body", issueBody(t, r, title), "Patrol could not read the checked HEAD.")

	r, i, _ = blameRunner(t, 0, 0)
	wt, head = checkedLane(t, r, i.ID)
	r.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		if argv[len(argv)-1] != "app-test" {
			return 0, nil
		}

		git(t, wt, "commit", "-q", "--allow-empty", "-m", "during the checks")
		fmt.Fprint(out, earlyFail)

		return 2, nil
	}

	if got, _ := r.checkAll(t.Context(), i, wt, makeCmds("app-test"), time.Minute); got.Result != tracker.ResPassed {
		t.Fatalf("end %+v", got)
	}

	mustContain(t, "body of a moved tree", issueBody(t, r, title), "Checked HEAD: "+head+".")
}

// landAs lands issue id as commit sha.
func landAs(t *testing.T, r *Checks, id int64, sha string) {
	t.Helper()

	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))
	noErr(t, r.t.SetLanded(t.Context(), id, sha))
}

func TestBlameFlakyBodySaysFixInTree(t *testing.T) {
	t.Parallel()

	const (
		title   = "Make TestEarly stable under load"
		unknown = "0123456789012345678901234567890123456789"
		in      = "is in the checked HEAD."
		out     = "is not in the checked HEAD."
		cannot  = "Patrol cannot tell whether the fix of #"
	)

	for name, c := range map[string]struct {
		// sha is the fix's commit, "head" or "later" for a real one, "" for none.
		sha string
		// wontfix adds a newer wontfix issue that names the test.
		merged, unread, wontfix bool
		// want is out for a comment on the fixed issue, else what a new issue says of the fix.
		want string
	}{
		"in HEAD":                {sha: "head", want: in},
		"not in HEAD":            {sha: "later", want: out},
		"not in HEAD, wontfix":   {sha: "later", wontfix: true, want: out},
		"merged into":            {sha: "head", merged: true, want: in},
		"merged into, not there": {sha: "later", merged: true, want: out},
		"unknown SHA":            {sha: unknown, want: cannot},
		"unread HEAD":            {sha: "head", unread: true, want: cannot},
		"local SHA":              {sha: engine.LocalSHAPrefix + "abc1234"},
		"no commit":              {},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, i, _ := blameRunner(t, 0, 0)
			wt, head := checkedLane(t, r, i.ID)
			put(t, filepath.Join(wt, "edit.txt"), "uncommitted")
			git(t, r.paths.Root, "commit", "-q", "--allow-empty", "-m", "a later fix")

			sha := c.sha
			switch sha {
			case "head":
				sha = head
			case "later":
				sha = git(t, r.paths.Root, "rev-parse", "HEAD")
			}

			old := queuedIssue(t, r, title)
			fixed := old

			if c.merged {
				fixed = queuedIssue(t, r, "the survivor")
				noErr(t, r.t.Merge(t.Context(), old, fixed, tracker.RolePatrol))
			}

			if sha == "" {
				noErr(t, r.t.SetState(t.Context(), fixed, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))
			} else {
				landAs(t, r, fixed, sha)
				noErr(t, r.t.SetState(t.Context(), fixed, tracker.RolePatrol, tracker.StateDone, tracker.Waiting{}))
			}

			if c.wontfix {
				settledIssue(t, r, title, tracker.StateWontfix)
			}

			tree := r.readTree(t.Context(), wt)
			if c.unread {
				tree = checkedTree{}
			}

			r.fileFlaky(t.Context(), i.ID, tree, flakyOf(earlyFail, nil, "TestEarly"), "")

			if c.want == out {
				requireOnlyTheChange(t, r)

				got := commentsOf(t, r, fixed)
				if len(got) == 0 {
					t.Fatalf("no comment on #%d", fixed)
				}

				mustContain(t, "comment", got[len(got)-1].Body, fmt.Sprintf("fix of #%d, commit %s, %s", fixed, sha, out))

				return
			}

			body := issueBody(t, r, title)
			mustContain(t, "body", body, fmt.Sprintf("It came back after #%d ", fixed))

			if c.want == "" {
				mustNotContain(t, "body", body, "The fix of", cannot)

				return
			}

			mustContain(t, "body", body, c.want, fmt.Sprintf("fix of #%d, commit %s,", fixed, sha))
		})
	}

	t.Run("repeat comment", func(t *testing.T) {
		t.Parallel()

		r, i, _ := blameRunner(t, 0, 0)
		wt, head := checkedLane(t, r, i.ID)
		open := queuedIssue(t, r, title)
		tree := r.readTree(t.Context(), wt)
		repeat := func() string {
			r.fileFlaky(t.Context(), i.ID, tree, flakyOf(earlyFail, nil, "TestEarly"), "")

			got := commentsOf(t, r, open)

			return got[len(got)-1].Body
		}

		body := repeat()
		mustContain(t, "comment", body, "\n\nChecked HEAD: "+head+".\n\n")
		mustNotContain(t, "comment", body, "fix of #")

		// A landed issue is open until it is done.
		landAs(t, r, open, head)

		mustContain(t, "comment with a fix", repeat(),
			fmt.Sprintf("Checked HEAD: %s. The fix of #%d, commit %s, is in the checked HEAD.", head, open, head))
	})
}

func TestSleptCommandFilesNoFlakyIssue(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 0)
	last := ""
	r.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		switch last = argv[len(argv)-1]; last {
		case "app-test":
			fmt.Fprint(out, earlyFail)

			return 2, nil
		case "app-after":
			fmt.Fprint(out, goFail("patrol/internal/cli", "TestLate"))

			return 2, nil
		}

		return 0, nil
	}
	r.Slept = func(time.Time) time.Duration {
		if last == "app-test" {
			return time.Minute
		}

		return 0
	}

	cmds := makeCmds("app-test", "app-after")
	end, _ := r.All(t.Context(), i, worktree(r, i.ID), cmds, time.Minute)

	if end.Result != tracker.ResPassed || end.Output.Runs[0].Slept != 60 || end.Output.Runs[1].Slept != 0 {
		t.Fatalf("end %+v", end)
	}

	mustContain(t, "report", end.Output.Report, "slept during "+cmds[0].String()+" (1m0s)")
	mustContain(t, "log", end.Output.Log, "the Mac slept 1m0s during "+cmds[0].String())

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change", "Make TestLate stable under load"}) {
		t.Errorf("open issues %q", titles)
	}
}

func TestCheckAllFlakyIssueShowsLoad(t *testing.T) {
	t.Parallel()

	for name, expires := range map[string]bool{"a later command fails": false, "the run's ctx ends": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			checkFlakyLoad(t, expires)
		})
	}
}

// startedStep starts a step on a new working issue.
func startedStep(t *testing.T, r *Checks, step, role string) (id, stepID int64) {
	t.Helper()

	id = groomedIssue(t, r)
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	st, err := r.t.StartStep(t.Context(), id, step, role, tracker.Tier{})
	noErr(t, err)

	return id, st.ID
}

// checkFlakyLoad runs a flaky app-test beside lint, then app-after, which fails or ends the run's ctx.
func checkFlakyLoad(t *testing.T, expires bool) {
	t.Helper()

	r, i, _ := blameRunner(t, 0, 0)
	noErr(t, r.t.PutGroom(t.Context(), i.ID, tracker.RoleLead, groom("docs/b.md")))
	noErr(t, r.t.SetState(t.Context(), i.ID, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	_, past := startedStep(t, r, tracker.StepChecks, tracker.RolePatrol)
	_, err := r.t.EndStep(t.Context(), past, &tracker.End{Result: tracker.ResPassed,
		Output: tracker.Output{Runs: []tracker.CheckRun{{Cmd: "make -C /old app-test", Seconds: 90}}}})
	noErr(t, err)

	coder, _ := startedStep(t, r, tracker.StepCode, tracker.RoleCoder)
	waiting, _ := startedStep(t, r, tracker.StepCI, tracker.RolePatrol)
	_, err = r.t.StartStep(t.Context(), i.ID, tracker.StepChecks, tracker.RolePatrol, tracker.Tier{})
	noErr(t, err)
	r.setMainSince(time.Now())

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	r.Exec = func(_ context.Context, _ string, argv []string, out io.Writer) (int, error) {
		switch argv[len(argv)-1] {
		case "app-test":
			// Recorded inside the run, so its second is never before the window's.
			if _, err := r.t.MainChecked(t.Context(), "head", "main checked",
				&tracker.End{Result: tracker.ResPassed, Minutes: 7}); err != nil {
				t.Error(err)
			}

			fmt.Fprint(out, earlyFail)

			return 2, nil
		case "app-after":
			if expires {
				cancel()
			}

			return 2, nil
		}

		return 0, nil
	}

	end, _ := r.checkAll(ctx, i, worktree(r, i.ID), makeCmds("app-test", "app-after", lintTarget), time.Minute)
	if end.Result == tracker.ResPassed {
		t.Fatalf("end %+v", end)
	}

	body := issueBody(t, r, "Make TestEarly stable under load")
	mustContain(t, "body", body, "early_test.go:9: boom",
		fmt.Sprintf("- #%d issue, step code (coder)", coder), "still running", "passed after 7 min", "- still running, started ")
	mustNotContain(t, "body", body, fmt.Sprintf("- #%d issue, step checks", i.ID), fmt.Sprintf("- #%d ", waiting),
		"nothing overlapped", "could not be read")

	lines := []string{`app-test: \d+s, median 90\.0s`, `app-after: \d+s, no median`}
	// lint's group runs at once, so the ctx may end before it starts.
	if !expires {
		lines = append(lines, `app-lint: \d+s, no median`)
	}

	for _, line := range lines {
		if !regexp.MustCompile(`(?m)^- ` + line + `$`).MatchString(body) {
			t.Errorf("body has no line %q: %q", line, body)
		}
	}
}

// jsonFailure is a failed test's events in the order go test -json gives them, the lines in logs logged before the
// assertion, with a package of a same-named passing test interlaced.
func jsonFailure(t *testing.T, logs ...string) []byte {
	t.Helper()

	const pkg, other = "patrol/internal/cli", "patrol/internal/web"

	line := func(p, test, out string) testEvent {
		return testEvent{Action: actOutput, Package: p, Test: test, Output: out + "\n"}
	}
	es := []testEvent{
		line(pkg, "TestEarly", "=== RUN   TestEarly"),
		line(other, "TestEarly", "=== RUN   TestEarly"),
		line(pkg, "TestEarly", "=== PAUSE TestEarly"),
		line(other, "TestEarly", "    web_test.go:1: other package"),
		line(pkg, "TestEarly", "=== CONT  TestEarly"),
	}

	for _, l := range logs {
		es = append(es, line(pkg, "TestEarly", l))
	}

	return eventLines(t, append(es,
		line(pkg, "TestEarly", "    network_internal_test.go:98: publisher never held"),
		line(pkg, "TestEarly/sub", "=== RUN   TestEarly/sub"),
		line(other, "TestEarly", "--- PASS: TestEarly (0.00s)"),
		testEvent{Action: actPass, Package: other, Test: "TestEarly"},
		line(pkg, "TestEarly/sub", "    network_internal_test.go:120: sub boom"),
		line(pkg, "TestEarly", "=== NAME  TestEarly"),
		line(pkg, "TestEarly", "--- FAIL: TestEarly (2.09s)"),
		line(pkg, "TestEarly/sub", "    --- FAIL: TestEarly/sub (0.00s)"),
		testEvent{Action: actFail, Package: pkg, Test: "TestEarly/sub"},
		testEvent{Action: actFail, Package: pkg, Test: "TestEarly"},
		line(pkg, "", "FAIL\t"+pkg+"\t2.4s"),
		testEvent{Action: actFail, Package: pkg},
	)...)
}

func TestBlameFlakyBodyHoldsAssertionFromJSON(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)
	events := jsonFailure(t, `time=2026-01-01T00:00:00Z level=INFO msg=listening`)

	end := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{jsonText(events)}, events, &end)

	body := issueBody(t, r, "Make TestEarly stable under load")
	mustContain(t, "body", body, "TestEarly of package `patrol/internal/cli` failed in",
		"network_internal_test.go:98: publisher never held", "network_internal_test.go:120: sub boom",
		"msg=listening", "--- FAIL: TestEarly (2.09s)")

	for _, no := range []string{"=== ", "other package", "--- PASS", "patrol/internal/web", "The whole output"} {
		if strings.Contains(body, no) {
			t.Errorf("body holds %q: %q", no, body)
		}
	}
}

// savedLog is the content of the file body names as the whole output.
func savedLog(t *testing.T, r *Checks, body, under string) string {
	t.Helper()

	_, rest, ok := strings.Cut(body, "The whole output: `")
	path, _, closed := strings.Cut(rest, "`")

	full := filepath.Join(r.paths.Root, path)
	if !ok || !closed || filepath.Dir(full) != under {
		t.Fatalf("body names no file under %s: %q", under, body)
	}

	data, err := os.ReadFile(full)
	noErr(t, err)

	return string(data)
}

func TestBlameFlakyLongOutputSavesLog(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 1)
	logs := make([]string, 0, checkTailLines+7)
	logs = append(logs, "    early_test.go:7: early assertion", "        want 1, got 2")

	for n := range checkTailLines + 5 {
		logs = append(logs, fmt.Sprintf("noise %d.", n))
	}

	events := jsonFailure(t, logs...)
	wt, head := checkedLane(t, r, i.ID)
	put(t, filepath.Join(wt, "edit.txt"), "uncommitted")

	end := failedEnd()
	blameAndFile(t, r, i, wt, []string{jsonText(events)}, events, &end)

	body := issueBody(t, r, "Make TestEarly stable under load")
	mustContain(t, "body", body, "early_test.go:7: early assertion\n        want 1, got 2\n", "sub boom")

	if strings.Contains(body, "noise 0.") {
		t.Errorf("body is not cut: %q", body)
	}

	saved := savedLog(t, r, body, filepath.Join(r.e.ItemDir(i.ID), "steps"))
	mustContain(t, "saved log", saved, "early assertion", "noise 0.", "noise 44.", "sub boom")

	if first := "Checked HEAD: " + head + " with uncommitted changes on top.\n"; !strings.HasPrefix(saved, first) {
		t.Errorf("saved log does not start with %q: %q", first, saved)
	}

	// Main's checks, a package-level name.
	const name = "patrol/internal/main"

	out := "panic: boom\n" + strings.Repeat("goroutine line\n", checkTailLines+1)
	onMain := checkedTree{head: head}
	r.fileFlaky(t.Context(), 0, onMain, flakyOf(out, nil, name), "")

	body = issueBody(t, r, fmt.Sprintf(flakyTitle, name))
	if got := savedLog(t, r, body, filepath.Join(r.paths.Work, "issues", "flaky")); got != onMain.line()+"\n"+out {
		t.Errorf("saved %q", got)
	}
}

func TestBlameFlakyPackageBodyHoldsOnlyItsOutput(t *testing.T) {
	t.Parallel()

	const (
		pkg, before, after = "patrol/internal/issueflow", "patrol/internal/patrol", "patrol/internal/web"
		unnamed            = "names no failed test"
	)

	line := func(p, out string) testEvent {
		return testEvent{Action: actOutput, Package: p, Output: out + "\n"}
	}

	// The other packages' lines surround pkg's, as parallel packages' events do.
	es := make([]testEvent, 0, 2*checkTailLines+20)
	es = append(es, line(before, "    patrol_test.go:5: before early"), line(pkg, "=== RUN   TestOwn"),
		line(pkg, "    own_test.go:3: own early"))

	for n := range checkTailLines + 5 {
		es = append(es, line(pkg, fmt.Sprintf("own noise %d.", n)), line(after, fmt.Sprintf("    web_test.go:%d: other", n)))
	}

	es = append(es, line(before, "FAIL\t"+before+"\t1.0s"), testEvent{Action: actFail, Package: before},
		line(pkg, "panic: own boom"), line(pkg, "FAIL\t"+pkg+"\t2.0s"), testEvent{Action: actFail, Package: pkg},
		line(after, "ok  \t"+after+"\t1.0s"), testEvent{Action: actPass, Package: after})
	events := eventLines(t, es...)

	for name, c := range map[string]struct {
		out    string
		events []byte
	}{
		"events": {jsonText(events), events},
		"text": {"    patrol_test.go:5: before early\nok  \t" + before + "\t1.0s\n    own_test.go:3: own early\n" +
			strings.Repeat("own noise 0.\n", checkTailLines+1) + "panic: own boom\nexit status 2\nFAIL\t" + pkg + "\t2.0s\n" +
			"    web_test.go:1: other\nFAIL\t" + after + "\t1.0s\nFAIL\n", nil},
	} {
		r, i, _ := blameRunner(t, 0, 1)
		r.fileFlaky(t.Context(), i.ID, checkedTree{}, flakyOf(c.out, c.events, pkg), "")

		body := issueBody(t, r, fmt.Sprintf(flakyTitle, pkg))
		saved := savedLog(t, r, body, filepath.Join(r.e.ItemDir(i.ID), "steps"))

		mustContain(t, name+" body", body, unnamed, "own_test.go:3: own early", "panic: own boom")
		mustContain(t, name+" saved log", saved, "own_test.go:3: own early", "own noise 0.", "FAIL\t"+pkg+"\t")

		for _, no := range []string{"patrol_test.go", "web_test.go", before, after, "=== RUN"} {
			if strings.Contains(body, no) || strings.Contains(saved, no) {
				t.Errorf("%s: holds %q: body %q, saved %q", name, no, body, saved)
			}
		}
	}

	r, i, _ := blameRunner(t, 0, 1)
	r.fileFlaky(t.Context(), i.ID, checkedTree{}, flakyOf(earlyFail, nil, "TestEarly"), "")

	if body := issueBody(t, r, "Make TestEarly stable under load"); strings.Contains(body, unnamed) {
		t.Errorf("named test's body: %q", body)
	}
}

func TestBlameFlakyBodyNamesEveryPackage(t *testing.T) {
	t.Parallel()

	const (
		cli, web = "patrol/internal/cli", "patrol/internal/web"
		unknown  = "could not tell its package from the output"
	)

	twoText := "--- FAIL: TestEarly (0.01s)\nFAIL\t" + web + "\t1.0s\n--- FAIL: TestEarly (0.01s)\nFAIL\t" + cli + "\t1.0s\n"
	twoEvents := eventLines(t, testEvent{Action: actFail, Package: web, Test: "TestEarly"},
		testEvent{Action: actFail, Package: cli, Test: "TestEarly"})

	for name, c := range map[string]struct {
		out    string
		events []byte
	}{
		"text":   {twoText, nil},
		"events": {"", twoEvents},
	} {
		r, i, _ := blameRunner(t, 0, 0)
		r.fileFlaky(t.Context(), i.ID, checkedTree{}, flakyOf(c.out, c.events, "TestEarly", "TestEarly"), "")

		if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change", "Make TestEarly stable under load"}) {
			t.Errorf("%s: open issues %q", name, titles)
		}

		body := issueBody(t, r, "Make TestEarly stable under load")
		mustContain(t, name+" body", body, "TestEarly of packages `"+cli+"`, `"+web+"` failed in")
		mustNotContain(t, name+" body", body, unknown)
	}

	r, i, _ := blameRunner(t, 0, 0)
	r.fileFlaky(t.Context(), i.ID, checkedTree{}, flakyOf(earlyFail, twoEvents, "TestLate"), "")

	body := issueBody(t, r, "Make TestLate stable under load")
	mustContain(t, "unplaced body", body, "TestLate failed in", unknown)
	mustNotContain(t, "unplaced body", body, "of package")
}

// vitestRed is vitest's failure section and summary in its colours: a file with a long DOM dump, a short one, two files
// sharing one error and a suite that did not load.
func vitestRed() string {
	const (
		rule = "\x1b[31m\x1b[2m⎯⎯⎯⎯⎯⎯⎯[%s]⎯\x1b[22m\x1b[39m\n\n"
		fail = "\x1b[41m\x1b[1m FAIL \x1b[22m\x1b[49m "
		sep  = "\x1b[2m > \x1b[22m"
	)

	var b strings.Builder

	b.WriteString(" \x1b[32m✓\x1b[39m src/ok.test.tsx\n\n" +
		"\x1b[31m⎯⎯⎯⎯⎯⎯⎯\x1b[39m\x1b[1m\x1b[41m Failed Tests 5 \x1b[49m\x1b[22m\x1b[31m⎯⎯⎯⎯⎯⎯⎯\x1b[39m\n\n")

	b.WriteString(fail + "src/pages/team.test.tsx" + sep + "Team" + sep + "opens a member\n" +
		"\x1b[31m\x1b[1mTestingLibraryElementError\x1b[22m: Unable to find role=\"heading\"\n\n")

	for n := range 3 * checkTailLines {
		fmt.Fprintf(&b, "      \x1b[36m<div>\x1b[31m dump %d.\n", n)
	}

	b.WriteString("\x1b[36m \x1b[2m❯\x1b[22m src/pages/team.test.tsx:\x1b[2m511:18\x1b[22m\x1b[39m\n" +
		"    \x1b[90m511|\x1b[39m     await heading()\n\n")
	fmt.Fprintf(&b, rule, "1/4")
	b.WriteString(fail + "src/ui/record-link.test.tsx" + sep + "RecordLink" + sep + "opens a Peek\n" +
		"\x1b[31m\x1b[1mAssertionError\x1b[22m: expected 'D1' to contain '2h'\x1b[39m\n\n")
	fmt.Fprintf(&b, rule, "2/4")
	b.WriteString(fail + "src/a.test.ts" + sep + "shared of a\n" + fail + "src/b.test.ts" + sep + "shared of b\n" +
		"\x1b[31m\x1b[1mError\x1b[22m: shared boom\x1b[39m\n\n")
	fmt.Fprintf(&b, rule, "3/4")
	b.WriteString(fail + "src/suite.test.ts [ src/suite.test.ts ]\n\x1b[31m\x1b[1mError\x1b[22m: no such module\x1b[39m\n\n")
	fmt.Fprintf(&b, rule, "4/4")
	b.WriteString("\n\x1b[2m Test Files \x1b[22m \x1b[1m\x1b[31m5 failed\x1b[39m\x1b[22m\nfailed steps: test\n" +
		"make: *** [ui-check] Error 1\n")

	return b.String()
}

func TestBlameFlakyVitestBodyHoldsItsOwnError(t *testing.T) {
	t.Parallel()

	const (
		team, link, a, b = "src/pages/team.test.tsx", "src/ui/record-link.test.tsx", "src/a.test.ts", "src/b.test.ts"
		suite, absent    = "src/suite.test.ts", "src/gone.test.ts"
	)

	r, i, _ := blameRunner(t, 0, 0)
	out := vitestRed()
	tree := checkedTree{head: "abc123", edits: true}
	r.fileFlaky(t.Context(), i.ID, tree, flakyOf(out, nil, team, link, a, b, suite, absent), "")

	errs := map[string]string{team: "Unable to find role", link: "to contain '2h'", a: "shared boom", suite: "no such module"}
	errs[b] = errs[a]
	shared := issueBody(t, r, flakyUITitle)

	for file, want := range errs {
		body := bodySection(t, shared, file)
		mustContain(t, file+" body", body, " FAIL  "+file+" ", want)
		mustNotContain(t, file+" body", body, "\x1b", "⎯", "Test Files")

		for _, no := range errs {
			if no != want {
				mustNotContain(t, file+" body", body, no)
			}
		}

		if got := strings.Contains(body, "whole"); got != (file == team) {
			t.Errorf("%s body names a saved file: %v: %q", file, got, body)
		}
	}

	body := bodySection(t, shared, team)
	mustContain(t, "long body", body, "opens a member", "lines cut", "team.test.tsx:511:18", "511|     await heading()")
	mustNotContain(t, "long body", body, "dump 60.")

	_, rest, _ := strings.Cut(body, "Its whole error blocks: `")
	path, _, _ := strings.Cut(rest, "`")
	saved, err := os.ReadFile(filepath.Join(r.paths.Root, path))
	noErr(t, err)
	mustContain(t, "saved blocks", string(saved), "dump 60.")

	if !strings.HasPrefix(string(saved), tree.line()+"\n") {
		t.Errorf("saved blocks lack the tree line: %q", saved)
	}

	mustNotContain(t, "saved blocks", string(saved), errs[link])

	body = bodySection(t, shared, absent)
	mustContain(t, "absent body", body, "no error block for it")
	mustNotContain(t, "absent body", body, "FAIL", errs[a])

	if got := savedLog(t, r, body, filepath.Join(r.e.ItemDir(i.ID), "steps")); got != tree.line()+"\n"+out {
		t.Errorf("saved %q", got)
	}

	// The checks keep a block that much later output follows.
	r, i, _ = blameRunner(t, 0, 0)
	r.Exec = func(ctx context.Context, _ string, argv []string, w io.Writer) (int, error) {
		if argv[len(argv)-1] != "ui-check" {
			return 0, nil
		}

		noErr(t, os.WriteFile(testFilesOf(ctx).vitest, []byte(`[{"file":"`+link+`","failed":true}]`), 0o600))
		fmt.Fprint(w, strings.Replace(out, "\n\x1b[2m Test Files", strings.Repeat("later output\n", 8<<10)+
			"\n\x1b[2m Test Files", 1))

		return 2, nil
	}

	end := checkAndFile(t, r, i, worktree(r, i.ID), makeCmds("ui-check"))
	if end.Result != tracker.ResPassed {
		t.Fatalf("end %+v", end)
	}

	mustContain(t, "early block", issueBody(t, r, flakyUITitle), errs[link])
}

// flakyOf is one find of the names.
func flakyOf(out string, events []byte, names ...string) []*flakyFound {
	return []*flakyFound{{names: names, out: out, events: events}}
}

// bodySection is a shared flaky issue's section of name.
func bodySection(t *testing.T, body, name string) string {
	t.Helper()

	_, rest, ok := strings.Cut(body, "\n\n## "+name+"\n\n")
	if !ok {
		t.Fatalf("no section of %s: %q", name, body)
	}

	section, _, _ := strings.Cut(rest, "\n\n## ")

	return section
}

func commentsOf(t *testing.T, r *Checks, id int64) []tracker.Comment {
	t.Helper()

	list, err := r.t.Comments(t.Context(), id)
	noErr(t, err)

	return list
}

// newestIssue is the id of the newest issue.
func newestIssue(t *testing.T, r *Checks) int64 {
	t.Helper()

	refs, err := r.issueRefs(t.Context())
	noErr(t, err)

	return refs[len(refs)-1].id
}

// goRed is go test's output of one failed test of the cli package, logging line.
func goRed(name, line string) string {
	return "--- FAIL: " + name + " (0.01s)\n    x_test.go:9: " + line + "\nFAIL\tpatrol/internal/cli\t0.4s\n"
}

func TestBlameFlakySharedIssue(t *testing.T) {
	t.Parallel()

	const file = "src/a.test.ts"

	r, i, _ := blameRunner(t, 0, 0)
	held := queuedIssue(t, r, "Make TestHeld stable under load")
	vitest := " FAIL  " + file + " > a\nError: vitest boom\n"
	goOut := goRed("TestEarly", "early boom") + goRed("TestLate", "late boom") + goRed("TestHeld", "held boom")
	found := []*flakyFound{
		{names: []string{"TestEarly", "TestLate", "TestHeld"}, out: goOut},
		{names: []string{file, "TestEarly"}, out: vitest},
	}

	r.fileFound(t.Context(), i.ID, checkedTree{}, time.Now(), nil, found)

	title := fmt.Sprintf(flakySharedTitle, 2, checksOf(i.ID))
	want := []string{"a change", "Make TestHeld stable under load", title, flakyUITitle}

	if titles := issueTitles(t, r); !slices.Equal(titles, want) {
		t.Fatalf("open issues %q", titles)
	}

	shared := newestIssue(t, r) - 1
	body := issueBody(t, r, title)
	mustContain(t, "list", body, "TestEarly, TestLate.")
	mustContain(t, "early", bodySection(t, body, "TestEarly"), "of package `patrol/internal/cli`", "early boom")
	mustContain(t, "late", bodySection(t, body, "TestLate"), "late boom")
	mustNotContain(t, "body", body, "held boom", "TestHeld", file)

	ui := issueBody(t, r, flakyUITitle)
	mustContain(t, "file", bodySection(t, ui, file), "vitest boom")

	for _, b := range []string{body, ui} {
		if n := strings.Count(b, "What ran beside these checks"); n != 1 {
			t.Errorf("%d load sections: %q", n, b)
		}
	}

	if got := commentsOf(t, r, held); len(got) != 1 || !strings.Contains(got[0].Body, "held boom") {
		t.Errorf("comments on the held issue: %+v", got)
	}

	// A retitled shared issue still holds its names; another one merged into it adds its own.
	noErr(t, r.t.SetTitle(t.Context(), shared, tracker.AuthorUser, "renamed"))
	noErr(t, r.t.Merge(t.Context(), held, shared, tracker.RolePatrol))

	r.fileFlaky(t.Context(), i.ID, checkedTree{}, found, "")

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change", "renamed", flakyUITitle}) {
		t.Fatalf("open issues after repeats %q", titles)
	}

	noErr(t, r.t.SetState(t.Context(), shared, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}))

	for _, name := range []string{"TestLate", "TestHeld"} {
		r.fileFlaky(t.Context(), i.ID, checkedTree{}, flakyOf(goOut, nil, name), "")
		mustContain(t, name+" citation", issueBody(t, r, fmt.Sprintf(flakyTitle, name)),
			fmt.Sprintf("It came back after #%d (renamed) settled.", shared))
	}
}

func TestBlameFlakyUIOneCause(t *testing.T) {
	t.Parallel()

	const a, b, c, d, e = "src/a.test.ts", "src/b.test.tsx", "src/c.test.ts", "src/d.test.ts", "src/e.test.ts"

	r, i, _ := blameRunner(t, 0, 0)
	file := func(name string) {
		r.fileFlaky(t.Context(), i.ID, checkedTree{}, flakyOf(" FAIL  "+name+" > x\nError: boom of "+name+"\n", nil, name), "")
	}
	wantTitles := func(want ...string) {
		t.Helper()

		if titles := issueTitles(t, r); !slices.Equal(titles, append([]string{"a change"}, want...)) {
			t.Fatalf("open issues %q", titles)
		}
	}
	// wantHeld checks that issue id got its n-th comment for name and holds it.
	wantHeld := func(id int64, n int, name string) {
		t.Helper()

		got := commentsOf(t, r, id)
		held, err := r.t.Get(t.Context(), id)
		noErr(t, err)

		if len(got) != n || !strings.Contains(got[n-1].Body, "boom of "+name) || !slices.Contains(held.Flaky, name) {
			t.Fatalf("#%d comments %+v, flaky %q", id, got, held.Flaky)
		}
	}

	file(a)
	wantTitles(flakyUITitle)
	mustContain(t, "body", bodySection(t, issueBody(t, r, flakyUITitle), a), "boom of "+a)

	first := newestIssue(t, r)
	noErr(t, r.t.SetTitle(t.Context(), first, tracker.AuthorUser, "renamed"))
	file(b)
	wantTitles("renamed")
	wantHeld(first, 1, b)

	survivor := queuedIssue(t, r, "the survivor")
	noErr(t, r.t.Merge(t.Context(), first, survivor, tracker.RolePatrol))

	before := len(commentsOf(t, r, survivor))

	file(c)
	wantTitles("the survivor")
	wantHeld(survivor, before+1, c)

	for _, to := range []tracker.State{tracker.StateWorking, tracker.StateLanded} {
		noErr(t, r.t.SetState(t.Context(), survivor, tracker.RolePatrol, to, tracker.Waiting{}))
	}

	before = len(commentsOf(t, r, survivor))

	file(c)
	wantTitles("the survivor")
	wantHeld(survivor, before+1, c)

	file(d)
	wantTitles("the survivor", flakyUITitle)

	// The newer load issue is found past the landed one.
	file(e)
	wantTitles("the survivor", flakyUITitle)
	wantHeld(newestIssue(t, r), 1, e)
}

func TestBlameFlakyGroupsByFile(t *testing.T) {
	t.Parallel()

	const (
		fileA = "app/internal/cli/a_test.go"
		fileB = "app/internal/cli/b_test.go"
	)

	r, i, _ := blameRunner(t, 0, 0)
	source := filepath.Join(r.paths.Root, "app", "internal", "featurelist")
	noErr(t, os.MkdirAll(source, 0o755))
	noErr(t, os.WriteFile(filepath.Join(source, "sleep_test.go"), []byte("package featurelist_test\n\n"+
		"var sleepAllowlist = []string{\n\t\"internal/cli/a_test.go\",\n}\n\n"+
		"var other = \"internal/cli/b_test.go\"\n"), 0o600))

	out := goRed("TestOne", "one boom") + goRed("TestTwo", "two boom") + goRed("TestThree", "three boom") +
		goRed("TestFour", "four boom")
	find := func(files map[string]string, names ...string) []*flakyFound {
		return []*flakyFound{{names: names, out: out, files: files}}
	}

	r.fileFlaky(t.Context(), i.ID, checkedTree{}, find(map[string]string{"TestOne": fileA, "TestTwo": fileA,
		"TestThree": fileB}, "TestOne", "TestTwo", "TestThree", "TestFour"), "")

	titleA, titleB := fmt.Sprintf(flakyFileTitle, fileA), fmt.Sprintf(flakyFileTitle, fileB)
	want := []string{"a change", titleA, titleB, fmt.Sprintf(flakyTitle, "TestFour")}

	if titles := issueTitles(t, r); !slices.Equal(titles, want) {
		t.Fatalf("open issues %q", titles)
	}

	body := issueBody(t, r, titleA)
	mustContain(t, "body", body, fileA, "TestOne, TestTwo", "testkit", "allowlist")
	mustNotContain(t, "body", body, "TestThree")

	unlisted := issueBody(t, r, titleB)
	mustContain(t, "unlisted body", unlisted, "Done when the whole file passes under the load of parallel checks")
	mustNotContain(t, "unlisted body", unlisted, "testkit", "synctest", "allowlist")

	// A later test of a file with an open issue comments on it.
	before := len(issueTitles(t, r))

	r.fileFlaky(t.Context(), i.ID+1, checkedTree{}, find(map[string]string{"TestFive": fileA}, "TestFive"), "")

	if n := len(issueTitles(t, r)); n != before {
		t.Fatalf("open issues %q", issueTitles(t, r))
	}

	refs, err := r.issueRefs(t.Context())
	noErr(t, err)

	k := slices.IndexFunc(refs, func(o issueRef) bool { return o.title == titleA })
	if k < 0 {
		t.Fatalf("no issue %q", titleA)
	}

	got := commentsOf(t, r, refs[k].id)
	if len(got) != 1 || !strings.Contains(got[0].Body, "TestFive") {
		t.Fatalf("comments %+v", got)
	}
}

func TestTestFile(t *testing.T) {
	t.Parallel()

	wt := t.TempDir()
	dir := filepath.Join(wt, "app", "internal", "cli")
	noErr(t, os.MkdirAll(dir, 0o755))
	noErr(t, os.WriteFile(filepath.Join(dir, "x_test.go"), []byte("package cli\n\nfunc TestX(t *testing.T) {}\n"), 0o600))

	for name, want := range map[string]string{
		"TestX": "app/internal/cli/x_test.go", "TestX/sub": "app/internal/cli/x_test.go", "TestY": "",
	} {
		if got := testFile(wt, "patrol/internal/cli", name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}

	if got := testFile(wt, "other/internal/cli", "TestX"); got != "" {
		t.Errorf("foreign package: %q", got)
	}
}

func TestBlameFlakyRepeatComments(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 0, 0)
	file := func(name, line string) {
		r.fileFlaky(t.Context(), i.ID, checkedTree{}, flakyOf(goRed(name, line), nil, name), "the load")
	}

	open := queuedIssue(t, r, "Make TestEarly/one stable under load")
	longer := queuedIssue(t, r, "Make TestPreviewSelfDiffStops stable under load")

	file("TestEarly", "--- FAIL: TestEarly/two")

	got := commentsOf(t, r, open)
	if len(got) != 1 || got[0].Author != tracker.RolePatrol || got[0].Kind != "" {
		t.Fatalf("comments %+v", got)
	}

	mustContain(t, "comment", got[0].Body, checksOf(i.ID), "TestEarly of package `patrol/internal/cli`",
		"TestEarly/two")
	mustNotContain(t, "comment", got[0].Body, "the load")

	want := []string{"a change", "Make TestEarly/one stable under load", "Make TestPreviewSelfDiffStops stable under load"}
	if titles := issueTitles(t, r); !slices.Equal(titles, want) {
		t.Fatalf("open issues %q", titles)
	}

	file("TestPreview", "preview boom")

	if body := issueBody(t, r, "Make TestPreview stable under load"); len(commentsOf(t, r, longer)) != 0 {
		t.Errorf("a longer name matched: %q", body)
	}

	// A chain of two merges ends in the open survivor.
	survivor := queuedIssue(t, r, "the survivor")
	middle := queuedIssue(t, r, "the middle")
	first, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginSteward,
		Title: "Make TestSlow stable under load", Body: "Error: Test timed out in 30000ms."})
	noErr(t, err)
	noErr(t, r.t.Merge(t.Context(), first, middle, tracker.RolePatrol))
	noErr(t, r.t.Merge(t.Context(), middle, survivor, tracker.RolePatrol))

	before := len(commentsOf(t, r, survivor))
	count := len(issueTitles(t, r))

	file("TestSlow", "Test timed out in 30000ms.")

	if got = commentsOf(t, r, survivor); len(got) != before+1 || len(issueTitles(t, r)) != count {
		t.Fatalf("comments %+v, open issues %q", got, issueTitles(t, r))
	}

	// Another failure of a merged test still goes to the survivor, not to a new issue.
	file("TestSlow", "boom")

	if got = commentsOf(t, r, survivor); len(got) != before+2 || len(issueTitles(t, r)) != count {
		t.Fatalf("comments %+v, open issues %q", got, issueTitles(t, r))
	}
}

func TestFailureLines(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct{ name, want string }{
		"test block":    {"TestEarly", "--- FAIL: TestEarly (0.01s)\n    early_test.go:9: boom"},
		"package-level": {"patrol/internal/cli", strings.TrimRight(earlyFail, "\n")},
		"unknown name":  {"TestLate", strings.TrimRight(earlyFail, "\n")},
	} {
		if got := failureLines(earlyFail, c.name); got != c.want {
			t.Errorf("%s: failureLines = %q, want %q", name, got, c.want)
		}
	}
}

func TestBlameMainRedAfterMergedIssueFilesAgain(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 1, 1)
	into := queuedIssue(t, r, "the survivor")
	fix := queuedIssue(t, r, mainRedTitle+"TestEarly", "TestEarly")
	noErr(t, r.t.Merge(t.Context(), fix, into, tracker.RolePatrol))

	end := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{earlyFail}, nil, &end)

	if strings.Contains(end.Output.Report, "an open issue names them") || !strings.Contains(end.Output.Report, "fixes main") {
		t.Errorf("report %q", end.Output.Report)
	}

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change", "the survivor", mainRedTitle + "TestEarly"}) {
		t.Errorf("open issues %q", titles)
	}
}

func TestBlameMainRedHolds(t *testing.T) {
	t.Parallel()

	r, i, mains := blameRunner(t, 1, 1)
	head, err := r.host.MainHead(t.Context())
	noErr(t, err)

	end := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{earlyFail}, nil, &end)

	if end.Result != tracker.ResFailed || end.Output.MainRed != head || end.Output.Log != "the log" {
		t.Fatalf("main red end %+v", end)
	}

	mustContain(t, "report", end.Output.Report, "fails the same tests: TestEarly", "fixes main")

	if _, err = os.Stat(filepath.Join(r.paths.Work, "issues", "main", ".git")); err != nil {
		t.Errorf("no main worktree: %v", err)
	}

	again := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{earlyFail}, nil, &again)
	mustContain(t, "report", again.Output.Report, "an open issue names them")

	if *mains != 1 {
		t.Errorf("main ran the tests %d times for one head", *mains)
	}

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change", mainRedTitle + "TestEarly"}) {
		t.Errorf("open issues %q", titles)
	}

	list, err := r.t.List(t.Context(), engine.OpenItems())
	noErr(t, err)

	k := slices.IndexFunc(list, func(i tracker.Item) bool { return len(i.MainRed) > 0 })
	if k < 0 {
		t.Fatal("no issue filed with main-red names")
	}

	id := list[k].ID
	noErr(t, r.t.SetTitle(t.Context(), id, tracker.RoleSteward, "Repair main"))

	retitled := failedEnd()
	blameAndFile(t, r, i, worktree(r, i.ID), []string{earlyFail}, nil, &retitled)
	mustContain(t, "report", retitled.Output.Report, "an open issue names them: Repair main")

	if titles := issueTitles(t, r); !slices.Equal(titles, []string{"a change", "Repair main"}) {
		t.Errorf("open issues after the retitle %q", titles)
	}

	stored, err := r.t.Get(t.Context(), id)
	noErr(t, err)

	fix := failedEnd()
	r.blame(t.Context(), &stored, worktree(r, i.ID), []string{earlyFail}, nil, &fix)

	if fix.Output.MainRed != "" {
		t.Errorf("the issue that fixes main waits for itself: %+v", fix)
	}
}

func TestBlameKeepsTheChangesFailure(t *testing.T) {
	t.Parallel()

	r, i, _ := blameRunner(t, 1, 0)

	for name, out := range map[string]string{
		"main passes": earlyFail,
		"lint":        "internal/x.go:1:1: unused (unused)\nmake: *** [check-app] Error 1\n",
		"build":       "FAIL\tpatrol/internal/cli [build failed]\n",
	} {
		end := failedEnd()
		blameAndFile(t, r, i, worktree(r, i.ID), []string{out}, nil, &end)

		if !reflect.DeepEqual(end, failedEnd()) {
			t.Errorf("%s: end %+v", name, end)
		}
	}
}

func TestFailedFiles(t *testing.T) {
	t.Parallel()

	got := failedFiles([]byte(`[{"file":"src/b.test.ts","failed":true},{"file":"src/c.test.ts"},{"file":"src/a.test.ts","failed":true}]`))
	if !slices.Equal(got, []string{"src/a.test.ts", "src/b.test.ts"}) {
		t.Errorf("failed files %q", got)
	}

	for name, in := range map[string]string{"bad": "{", "empty": "", "none": `[{"file":"a","failed":false}]`} {
		if got := failedFiles([]byte(in)); got != nil {
			t.Errorf("%s: %q", name, got)
		}
	}
}

var errBoom = errors.New("boom")

func TestBlameUI(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		exit int
		err  error
		want string
	}{
		"red on main":     {1, nil, "; vitest failed: src/a.test.ts; red on main "},
		"red on branch":   {0, nil, "; vitest failed: src/a.test.ts; red only on the branch"},
		"main not tested": {0, errBoom, "; could not check main: boom"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, i, _ := blameRunner(t, 1, 0)
			head, err := r.host.MainHead(t.Context())
			noErr(t, err)

			var argvs [][]string

			r.Exec = func(_ context.Context, _ string, argv []string, _ io.Writer) (int, error) {
				argvs = append(argvs, argv)

				return tc.exit, tc.err
			}

			for range 2 {
				end := failedEnd()
				end.Output.Runs = []tracker.CheckRun{{Cmd: "make check-ui", Result: tracker.ResFailed, Red: []string{"src/a.test.ts"}}}
				r.uiNote(t.Context(), worktree(r, i.ID), &end, 0)

				if end.Result != tracker.ResFailed {
					t.Fatalf("result %q", end.Result)
				}

				mustContain(t, "report", end.Output.Report, tc.want)

				if name == "red on main" {
					mustContain(t, "report", end.Output.Report, head[:shortSHA])
				}
			}

			wantRuns := 1
			if tc.err != nil {
				wantRuns = 2
			}

			if len(argvs) != wantRuns {
				t.Fatalf("npm ran %d times", len(argvs))
			}

			dir := filepath.Join(r.paths.Work, "issues", "main")
			if want := []string{"npm", "--prefix", filepath.Join(dir, "ui"), "run", "test", "--", "src/a.test.ts"}; !slices.Equal(argvs[0], want) {
				t.Errorf("argv %q", argvs[0])
			}
		})
	}
}
