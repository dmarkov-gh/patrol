package patrol

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/issueflow"
	"patrol/internal/partflow"
	"patrol/internal/proc"
	"patrol/internal/scheduler"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasks"
	"patrol/internal/tracker"
	build "patrol/internal/version"
	"patrol/internal/web"
)

func TestDeskIssueReadsSkipWriter(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)

	ro, err := storetest.OpenRead(t, p.paths)
	noErr(t, err)

	p.tracker = tracker.New(p.db)
	p.ro, p.boardTracker = ro, tracker.New(ro)

	id, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "read me"})
	noErr(t, err)

	conn, err := p.db.Conn(t.Context())
	noErr(t, err)

	t.Cleanup(func() { _ = conn.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), heldWriterWait)
	defer cancel()

	d := desk{p: p}

	if v, verr := d.IssueView(ctx, id); verr != nil || v.Title != "read me" {
		t.Errorf("view %q, %v", v.Title, verr)
	}

	if _, err = d.IssueBanter(ctx, id, ""); err != nil {
		t.Errorf("banter: %v", err)
	}

	if _, err = d.ItemDocs(ctx, id, tracker.DocGroom); err != nil {
		t.Errorf("docs: %v", err)
	}
}

func TestDeskIssueBanterWakesAsleepFeature(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.boardTracker = p.tracker

	ctx := t.Context()

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "held"})
	noErr(t, err)
	noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWaiting, tracker.Waiting{Reason: tracker.WaitFeature, Ref: "kind"}))

	for _, tc := range []struct {
		asleep bool
		what   string
	}{{true, "wakes"}, {false, "waits for"}} {
		p.pauseMu.Lock()
		p.feat = map[string]featureState{"kind": {Live: true, Ready: !tc.asleep, Asleep: tc.asleep}}
		p.pauseMu.Unlock()

		page, berr := desk{p: p}.IssueBanter(ctx, id, "")
		noErr(t, berr)

		if !slices.ContainsFunc(page.Entries, func(e web.BanterEntry) bool {
			return e.Line != nil && e.Line.What == tc.what && e.Line.Text == "kind"
		}) {
			t.Errorf("asleep %v: no %q kind line in %+v", tc.asleep, tc.what, page.Entries)
		}
	}
}

func TestNewIssueKeepsWholeText(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.web = &web.Server{}
	d := desk{p: p}
	long := strings.Repeat("я", titleRunes+20)

	for _, tc := range []struct{ text, title, body string }{
		{" line one\nline two \n", "line one", "line one\nline two"},
		{"only line", "only line", "only line"},
		{long + "\nrest", strings.Repeat("я", titleRunes), long + "\nrest"},
	} {
		id, err := d.NewIssue(t.Context(), tracker.CategoryBug, tc.text, nil, nil)
		if err != nil {
			t.Fatal(err)
		}

		i, err := p.tracker.Get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}

		if i.Title != tc.title || i.Body != tc.body {
			t.Errorf("%q: title %q body %q", tc.text, i.Title, i.Body)
		}
	}
}

func TestCommentWithOnlyFilesLands(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.web = &web.Server{}
	d, ctx := desk{p: p}, t.Context()
	notes := []tracker.Blob{{Name: "notes.md", Data: []byte("# notes")}}

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "bug"})
	if err != nil {
		t.Fatal(err)
	}

	cid, err := d.CommentIssue(ctx, id, "", nil, notes)
	if err != nil {
		t.Fatal(err)
	}

	comments, err := p.tracker.Comments(ctx, id)
	if err != nil || len(comments) != 1 || comments[0].ID != cid || comments[0].Body != filesOnly {
		t.Fatalf("comments %+v %v", comments, err)
	}

	assertCommentDoc(t, p, id, cid)
}

// assertCommentDoc checks the item holds exactly one document, stored with comment cid.
func assertCommentDoc(t *testing.T, p *Patrol, id, cid int64) {
	t.Helper()

	arts, err := p.tracker.Artifacts(t.Context(), id)
	if err != nil || len(arts) != 1 || arts[0].Comment != cid || arts[0].Kind != tracker.ArtDoc {
		t.Fatalf("artifacts %+v %v", arts, err)
	}
}

func TestEmptyCommentIsRefused(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.web = &web.Server{}

	id, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "bug"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = (desk{p}).CommentIssue(t.Context(), id, " ", nil, nil); err == nil {
		t.Error("an empty comment landed")
	}
}

func TestFileOnlyCommentDoesNotAnswerAReplyAsk(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.web = &web.Server{}
	d, ctx := desk{p: p}, t.Context()

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "bug"})
	if err != nil {
		t.Fatal(err)
	}

	ask, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "which?",
		Options: []tracker.Option{{Key: "Answer", Label: "reply", Action: tracker.ActReply}}})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = d.CommentIssue(ctx, id, "", nil, []tracker.Blob{{Name: "n.md", Data: []byte("x")}}); err == nil {
		t.Fatal("a lone file answered the ask")
	}

	asks, err := p.tracker.Asks(ctx, id)
	if err != nil || len(asks) != 1 || asks[0].ID != ask || asks[0].Answered != 0 {
		t.Fatalf("asks %+v %v", asks, err)
	}
}

func TestStepAskAnswerFilesOnReply(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)
	p.web = &web.Server{}
	d, ctx := desk{p: p}, t.Context()

	id, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "bug"})
	noErr(t, err)

	ask, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "which?",
		Options: []tracker.Option{{Key: "Answer", Label: "reply", Action: tracker.ActReply}}})
	noErr(t, err)

	noErr(t, d.Answer(ctx, ask, "Answer", "see the shot", []tracker.Blob{{Name: "shot.png", Data: []byte("\x89PNG\r\n\x1a\n")}}, nil))

	reply, err := bus.ReplyOf(ctx, p.db, ask)
	if err != nil || reply == 0 {
		t.Fatalf("reply %d, %v", reply, err)
	}

	path, kind := d.DeliveryFile(reply, 1)
	if want := filepath.Join(bus.Dir(p.paths.Work, reply), "1-shot.png"); path != want || kind != "image" {
		t.Errorf("delivery file %q %q; want %q image", path, kind, want)
	}

	arts, err := p.tracker.Artifacts(ctx, id)
	if err != nil || len(arts) != 1 || arts[0].Ask != ask || arts[0].Kind != tracker.ArtShot || arts[0].Path != path {
		t.Fatalf("artifacts %+v, %v; want the shot at %s", arts, err, path)
	}

	brief, err := p.tracker.Brief(ctx, id, tracker.RoleSteward)
	if err != nil || !strings.Contains(brief, path) {
		t.Errorf("brief %q does not list %s, %v", brief, path, err)
	}
}

func TestAnswerRefusedWhileSketchChatOpen(t *testing.T) {
	t.Parallel()

	p, id := commentIssue(t)
	d, ctx := desk{p: p}, t.Context()

	ask, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "which?",
		Options: []tracker.Option{{Key: "Answer", Label: "reply", Action: tracker.ActReply}}})
	noErr(t, err)

	run, _ := openedIssueSketch(t, p, id)

	if err = d.Answer(ctx, ask, "Answer", "this one", nil, nil); !errors.Is(err, tracker.ErrState) {
		t.Fatalf("answer beside the open chat: %v, want ErrState", err)
	}

	asks, err := p.tracker.Asks(ctx, id)
	if err != nil || len(asks) != 1 || asks[0].Answered != 0 {
		t.Fatalf("asks %+v, %v; want the ask open", asks, err)
	}

	run.Result = area.EndClosed
	noErr(t, p.areaRuns().End(ctx, &run))
	noErr(t, d.Answer(ctx, ask, "Answer", "this one", nil, nil))
}

// commentIssue is a Patrol with an issue moved through states.
func commentIssue(t *testing.T, states ...tracker.State) (p *Patrol, issue int64) {
	t.Helper()

	p, ctx := areaPatrol(t), t.Context()
	p.web = &web.Server{}
	p.runner = issueflow.Build(p.paths, p.tracker, p.sessions, &issueflow.Config{})

	issue, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "needs a step"})
	noErr(t, err)

	for _, to := range states {
		noErr(t, p.tracker.SetState(ctx, issue, tracker.RolePatrol, to, tracker.Waiting{}))
	}

	return p, issue
}

// commentPatrol is commentIssue with an ask bound at bind.
func commentPatrol(t *testing.T, bind string, states ...tracker.State) (p *Patrol, issue, ask int64) {
	t.Helper()

	p, issue = commentIssue(t, states...)

	ask, err := p.areaRuns().AddItemAsk(t.Context(), issue, 0, &tracker.StepAsk{Text: "apply it", Bind: bind})
	noErr(t, err)

	return p, issue, ask
}

func TestCommentIssueAnswersLandedAfterLandAsk(t *testing.T) {
	t.Parallel()

	p, id, ask := commentPatrol(t, tracker.BindAfterLand, tracker.StateGroomed, tracker.StateWorking, tracker.StateLanded)
	ctx := t.Context()

	if _, err := (desk{p}).CommentIssue(ctx, id, " applied it ", nil, nil); err != nil {
		t.Fatal(err)
	}

	got, err := p.areaRuns().AskByID(ctx, ask)
	if err != nil || got.State != area.AskAnswered || got.Answer != "applied it" {
		t.Errorf("ask %+v, %v, want answered with the comment", got, err)
	}

	comments, err := p.tracker.Comments(ctx, id)
	if err != nil || len(comments) != 0 {
		t.Errorf("comments %+v, %v, want none", comments, err)
	}

	q, err := p.areaRuns().Messages(ctx, tracker.RoleSteward, 10, true)
	if err != nil || len(q) != 1 || !strings.Contains(q[0].Body, "applied it") {
		t.Errorf("queued %+v, %v, want the answer for the steward", q, err)
	}
}

func TestCommentIssueSkipsChecks(t *testing.T) {
	t.Parallel()

	p, id := commentIssue(t, tracker.StateGroomed, tracker.StateWorking)
	ctx := t.Context()

	_, err := p.areaRuns().AddItemCheck(ctx, id, 0, tracker.RoleSteward, &tracker.StepAsk{Text: "apply it", Bind: tracker.BindAfterLand})
	noErr(t, err)

	if _, err = (desk{p}).CommentIssue(ctx, id, "applied it", nil, nil); err != nil {
		t.Fatal(err)
	}

	checks, err := p.areaRuns().OpenChecksOfItem(ctx, id)
	if err != nil || len(checks) != 1 {
		t.Errorf("checks %+v, %v, want the one check open", checks, err)
	}

	comments, err := p.tracker.Comments(ctx, id)
	if err != nil || len(comments) != 1 || comments[0].Body != "applied it" {
		t.Errorf("comments %+v, %v, want the plain comment", comments, err)
	}
}

func TestCommentIssueAnswersBeforeAsk(t *testing.T) {
	t.Parallel()

	p, id, ask := commentPatrol(t, "before:code", tracker.StateGroomed, tracker.StateWorking)
	ctx := t.Context()

	if _, err := (desk{p}).CommentIssue(ctx, id, "not now", nil, nil); err != nil {
		t.Fatal(err)
	}

	got, err := p.areaRuns().AskByID(ctx, ask)
	if err != nil || got.State != area.AskAnswered || got.Answer != "not now" {
		t.Errorf("ask %+v, %v, want answered with the comment", got, err)
	}

	wantWorkingWithUserComment(t, p, id, "not now")
}

func TestCommentIssueStepAskFirst(t *testing.T) {
	t.Parallel()

	p, id, ask := commentPatrol(t, "before:code", tracker.StateGroomed, tracker.StateWorking)
	ctx := t.Context()

	stepAsk, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "which?",
		Options: []tracker.Option{{Key: "Answer", Label: "reply", Action: tracker.ActReply}}})
	noErr(t, err)

	if _, err = (desk{p}).CommentIssue(ctx, id, "this one", nil, nil); err != nil {
		t.Fatal(err)
	}

	asks, err := p.tracker.Asks(ctx, id)
	if err != nil || len(asks) != 1 || asks[0].ID != stepAsk || asks[0].Answered == 0 {
		t.Errorf("step asks %+v, %v, want the step ask answered", asks, err)
	}

	got, err := p.areaRuns().AskByID(ctx, ask)
	if err != nil || got.State != area.AskOpen {
		t.Errorf("area ask %+v, %v, want open", got, err)
	}
}

func TestSayAreaRefusals(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	p.web = &web.Server{}

	if err := (desk{p}).SayArea(ctx, "ghost", "hi", nil, nil); !errors.Is(err, web.ErrNoArea) {
		t.Errorf("unknown area: %v", err)
	}

	if err := (desk{p}).SayArea(ctx, "keeper", "hi", nil, []tracker.Blob{{Name: "bin", Data: []byte{0, 1}}}); !errors.Is(err, tracker.ErrDocType) {
		t.Errorf("binary doc: %v", err)
	}

	if msgs, err := p.areaRuns().Messages(ctx, "keeper", 5, true); err != nil || len(msgs) != 0 {
		t.Errorf("refused messages queued: %+v %v", msgs, err)
	}

	if got, _ := (desk{p}).AreaFile(1, 1); got != "" {
		t.Errorf("file of no message: %q", got)
	}
}

func TestChatFilesStored(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	d := desk{p: p}

	if _, err := d.ChatFiles(nil, []tracker.Blob{{Name: "bin", Data: []byte{0, 1}}}); !errors.Is(err, tracker.ErrDocType) {
		t.Errorf("binary doc: %v", err)
	}

	if _, err := os.Stat(filepath.Join(p.paths.Work, "shared", "tmp")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("refused upload wrote the folder: %v", err)
	}

	docs := []tracker.Blob{{Name: "notes.md", Data: []byte("# notes")}, {Name: "a b.txt", Data: []byte("plain")}}

	paths, err := d.ChatFiles(nil, docs)
	if err != nil || len(paths) != len(docs) {
		t.Fatalf("paths %q, %v", paths, err)
	}

	for k, rel := range paths {
		if !strings.HasPrefix(rel, "_work/shared/tmp/") {
			t.Errorf("path %q is not under _work/shared/tmp", rel)
		}

		if got, err := os.ReadFile(filepath.Join(p.paths.Root, rel)); err != nil || !bytes.Equal(got, docs[k].Data) {
			t.Errorf("%s: %q, %v", rel, got, err)
		}
	}
}

func TestGreetLogsARestartOnlyUnderANewBuild(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	p.tracker = tracker.New(p.db)

	p.greet(t.Context(), build.String())

	es, err := p.tracker.Feed(t.Context(), 0, 0, 0)
	if err != nil || len(es) != 0 {
		t.Fatalf("same build wrote %+v, %v", es, err)
	}

	p.greet(t.Context(), "old")

	es, err = p.tracker.Feed(t.Context(), 0, 0, 0)
	if err != nil || len(es) != 1 || es[0].Kind != tracker.EventRestarted || es[0].Item != 0 {
		t.Fatalf("entries %+v, %v", es, err)
	}
}

func TestResearchFile(t *testing.T) {
	t.Parallel()

	p := pauseTestPatrol(t)
	d := desk{p: p}
	dir := filepath.Join(p.paths.Work, "tasks", "research", "s")

	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	for name, text := range map[string]string{"report.md": "# R", "notes-a.md": "n", "task.md": "t"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct{ slug, name, want string }{
		{"s", "report.md", "# R"},
		{"s", "notes-a.md", "n"},
	} {
		if got, err := d.ResearchFile(tc.slug, tc.name); err != nil || got != tc.want {
			t.Errorf("%s/%s: %q, %v", tc.slug, tc.name, got, err)
		}
	}

	for _, tc := range []struct{ slug, name string }{
		{"s", "../x"}, {"s", "task.md"}, {"..", "report.md"}, {"S", "report.md"}, {"s", "notes-b.md"},
	} {
		if _, err := d.ResearchFile(tc.slug, tc.name); !errors.Is(err, errNoFile) {
			t.Errorf("%s/%s: error %v, want errNoFile", tc.slug, tc.name, err)
		}
	}
}

func TestDiffScope(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		asked          string
		pushed, beyond bool
		want           string
	}{
		{"", false, true, "branch"},
		{"round", false, true, "branch"},
		{"", true, true, "round"},
		{"", true, false, "branch"},
		{"round", true, false, "round"},
		{"branch", true, true, "branch"},
	} {
		if got := diffScope(tc.asked, tc.pushed, tc.beyond); got != tc.want {
			t.Errorf("%+v: %s, want %s", tc, got, tc.want)
		}
	}
}

func TestReplyOption(t *testing.T) {
	t.Parallel()

	opts := []tracker.Option{{Key: "A", Action: tracker.ActApprove}, {Key: "B", Action: tracker.ActReply}}
	asks := []tracker.Ask{{ID: 1, Options: opts, Answered: 5}, {ID: 2, Options: opts}}

	if ask, key := replyOption(asks); ask != 2 || key != "B" {
		t.Errorf("waiting ask: %d %q", ask, key)
	}

	if ask, _ := replyOption(asks[:1]); ask != 0 {
		t.Errorf("answered ask taken: %d", ask)
	}
}

func TestTaskTreesLeftover(t *testing.T) {
	t.Parallel()

	p, ctx := stopPatrol(t), t.Context()
	repo := filepath.Join(p.paths.Repos, "grp", "svc")

	if _, err := proc.Git(ctx, repo, "update-ref", "refs/remotes/origin/HEAD", "HEAD"); err != nil {
		t.Fatal(err)
	}

	id, _ := stopPart(t, p)
	if err := p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWontfix, tracker.Waiting{}); err != nil {
		t.Fatal(err)
	}

	if trees := taskTrees(ctx, p, "AB-1"); len(trees) != 1 || trees[0].Dir != "grp/svc" || trees[0].Branch != "AB-1-api" {
		t.Fatalf("a settled row's worktree on disk: %+v, want it listed", trees)
	}

	if _, err := taskTree(ctx, p, "AB-1", "grp/svc", "AB-1-api"); err != nil {
		t.Errorf("diff scope of a settled row's worktree: %v", err)
	}

	if _, err := p.command(ctx, "worktree-remove", "AB-1 grp/svc AB-1-api"); err != nil {
		t.Fatal(err)
	}

	if trees := taskTrees(ctx, p, "AB-1"); len(trees) != 0 {
		t.Errorf("after the removal: %+v, want none", trees)
	}
}

func TestTreeCountsEdit(t *testing.T) {
	t.Parallel()

	ctx, dir := t.Context(), t.TempDir()
	git := func(args ...string) {
		t.Helper()

		_, err := proc.Git(ctx, dir, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
	}

	file := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	git("init", "-q")
	git("add", "a.txt")
	git("commit", "-q", "-m", "first")
	git("update-ref", "refs/remotes/origin/HEAD", "HEAD")

	adds, dels, err := treeCounts(ctx, dir)
	if err != nil || adds != 0 || dels != 0 {
		t.Fatalf("clean tree: +%d -%d %v", adds, dels, err)
	}

	if err = os.WriteFile(file, []byte("one\nthree\nfour\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	adds, dels, err = treeCounts(ctx, dir)
	if err != nil || adds != 2 || dels != 1 {
		t.Errorf("edited tree: +%d -%d %v, want +2 -1", adds, dels, err)
	}
}

func TestTaskCall(t *testing.T) {
	t.Parallel()

	p, _ := callPatrol(t)
	ctx := t.Context()

	// Each step changes what the one before left.
	for _, c := range []struct {
		name    string
		step    func() error
		call    string
		waiting int
	}{
		{"ended, nothing waiting", func() error { return nil }, tasks.CallReady, 0},
		{"tasks not ready", func() error {
			p.feat = map[string]featureState{"tasks": {Live: true, Holder: "work-net"}}

			return nil
		}, "", 0},
		{"two notes and a patrol message", func() error {
			p.feat = nil

			for _, from := range []string{userName, userName, patrolName} {
				if _, err := p.sessions.Say(ctx, "K-1", from, "text"); err != nil {
					return err
				}
			}

			return nil
		}, tasks.CallReady, 2},
		{"stopping", func() error {
			p.stopping.Store(true)

			return nil
		}, "", 2},
		{"stopped", func() error {
			p.stopping.Store(false)

			return p.tasks.SetRun(ctx, "K-1", tracker.RunStop, userName)
		}, "", 2},
		{"on call", func() error {
			err := p.tasks.SetRun(ctx, "K-1", tracker.RunAuto, userName)

			return errors.Join(err, p.sessions.Set(ctx, "K-1", map[string]any{"state": session.StateRunning}))
		}, tasks.CallRunning, 2},
		{"no row", func() error {
			_, err := p.db.ExecContext(ctx, `DELETE FROM session WHERE name = 'K-1'`)

			return err
		}, "", 2},
	} {
		if err := c.step(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		out := &web.TaskDetail{Key: "K-1"}
		if err := taskCall(ctx, p, out); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}

		if out.Call != c.call || out.Waiting != c.waiting {
			t.Errorf("%s: call %q, waiting %d; want %q, %d", c.name, out.Call, out.Waiting, c.call, c.waiting)
		}
	}
}

var shipFindings = []contract.Finding{
	{Severity: contract.SeverityShould, Path: "a.go", Line: 4, Text: "read once"},
	{Severity: contract.SeverityNit, Path: "b.go", Line: 9, Text: "rename"},
}

// findingsAsk is a part asking Ship with the two findings.
func findingsAsk(t *testing.T) (p *Patrol, id int64) {
	t.Helper()

	p = designPatrol(t)
	p.web = &web.Server{}
	p.sched = scheduler.New(t.Context())
	id, _ = askingPartWith(t, p, shipFindings)

	return p, id
}

func TestShipPartReworkCarriesTextAndFixFindings(t *testing.T) {
	t.Parallel()

	p, id := findingsAsk(t)
	noErr(t, desk{p: p}.ShipPart(t.Context(), id, []string{"anna"}, "also add a test", []int{0}, []int{1}, tracker.MRText{}, nil, nil))

	asks, err := p.tracker.Asks(t.Context(), id)
	noErr(t, err)

	a := asks[len(asks)-1]
	if a.AnswerKey != "Rework" || !strings.HasPrefix(a.AnswerText, "also add a test\n\nFix these findings:\n- ") ||
		!strings.Contains(a.AnswerText, "a.go:4 — read once") || strings.Contains(a.AnswerText, "rename") {
		t.Errorf("answer %q %q, want Rework with the text and only the fix finding", a.AnswerKey, a.AnswerText)
	}

	got, err := p.tracker.AcceptedFindings(t.Context(), id)
	noErr(t, err)

	if !slices.Equal(got, shipFindings[1:]) {
		t.Errorf("accepted %+v, want the nit", got)
	}
}

func TestShipPartTextOnlyReworks(t *testing.T) {
	t.Parallel()

	p, id := findingsAsk(t)
	noErr(t, desk{p: p}.ShipPart(t.Context(), id, nil, "  rename it first  ", nil, nil, tracker.MRText{}, nil, nil))

	asks, err := p.tracker.Asks(t.Context(), id)
	noErr(t, err)

	if a := asks[len(asks)-1]; a.AnswerKey != "Rework" || a.AnswerText != "rename it first" {
		t.Errorf("answer %q %q, want Rework with the text", a.AnswerKey, a.AnswerText)
	}

	got, err := p.tracker.AcceptedFindings(t.Context(), id)
	noErr(t, err)

	if !slices.Equal(got, shipFindings) {
		t.Errorf("accepted %+v, want both", got)
	}
}

func TestShipPartUnpickedShips(t *testing.T) {
	t.Parallel()

	p, id := findingsAsk(t)
	noErr(t, desk{p: p}.ShipPart(t.Context(), id, []string{"anna"}, "", nil, nil, tracker.MRText{}, nil, nil))

	asks, err := p.tracker.Asks(t.Context(), id)
	noErr(t, err)

	if a := asks[len(asks)-1]; a.AnswerKey != "Ship" || a.AnswerText != "anna" {
		t.Errorf("answer %q %q, want Ship by anna", a.AnswerKey, a.AnswerText)
	}

	got, err := p.tracker.AcceptedFindings(t.Context(), id)
	noErr(t, err)

	if !slices.Equal(got, shipFindings) {
		t.Errorf("accepted %+v, want both", got)
	}
}

func TestShipPartEditsMRText(t *testing.T) {
	t.Parallel()

	p, id := findingsAsk(t)
	ctx := t.Context()
	noErr(t, p.tracker.SetState(ctx, id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	st, err := p.tracker.StartStep(ctx, id, tracker.StepDraft, tracker.RoleEditor, tracker.Tier{})
	noErr(t, err)

	_, err = p.tracker.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone,
		Output: tracker.Output{Subject: "Add api", Description: "- adds it"}})
	noErr(t, err)

	d := desk{p: p}
	for _, subject := range []string{"two\nlines", strings.Repeat("я", 73)} {
		if err = d.ShipPart(ctx, id, nil, "", nil, nil, tracker.MRText{Subject: subject}, nil, nil); err == nil {
			t.Errorf("subject %q accepted", subject)
		}
	}

	asks, err := p.tracker.Asks(ctx, id)
	noErr(t, err)

	if asks[len(asks)-1].Answered != 0 {
		t.Fatal("a refusal answered the ask")
	}

	steps, err := p.tracker.Steps(ctx, id, 0)
	noErr(t, err)

	draft := partflow.MRDraft(steps).ID
	noErr(t, p.tracker.EditMRText(ctx, id, draft, draft, tracker.MRText{Subject: "First edit"}))
	noErr(t, d.ShipPart(ctx, id, []string{"anna"}, "", nil, nil, tracker.MRText{Description: "- mine"}, nil, nil))

	steps, err = p.tracker.Steps(ctx, id, 0)
	noErr(t, err)

	if o := partflow.MRDraft(steps).Output; o.Subject != "First edit" || o.Description != "- mine" {
		t.Errorf("draft %q %q, want both edits", o.Subject, o.Description)
	}

	var got [4]string

	noErr(t, p.db.QueryRowContext(ctx, `SELECT agent_subject, agent_description, subject, description FROM mr_text
		WHERE step = ?`, draft).Scan(&got[0], &got[1], &got[2], &got[3]))

	if want := [4]string{"Add api", "- adds it", "First edit", "- mine"}; got != want {
		t.Errorf("mr_text %q, want %q", got, want)
	}
}

func TestShipPartRefusals(t *testing.T) {
	t.Parallel()

	p, id := findingsAsk(t)
	d := desk{p: p}

	for name, c := range map[string]struct {
		fix, accept []int
		docs        []tracker.Blob
	}{
		"out of range":         {nil, []int{0, 2}, nil},
		"picked twice":         {[]int{0}, []int{0, 1}, nil},
		"files without a note": {nil, nil, []tracker.Blob{{Name: "a.md", Data: []byte("x")}}},
	} {
		if err := d.ShipPart(t.Context(), id, nil, "", c.fix, c.accept, tracker.MRText{}, nil, c.docs); err == nil {
			t.Errorf("%s accepted", name)
		}
	}

	if err := p.tapPart(t.Context(), "ship", strconv.FormatInt(id, 10)); err == nil || !strings.Contains(err.Error(), "Ship form") {
		t.Errorf("ship tap on an ask with findings: %v", err)
	}

	asks, err := p.tracker.Asks(t.Context(), id)
	noErr(t, err)

	if asks[len(asks)-1].Answered != 0 {
		t.Error("a refusal answered the ask")
	}
}
