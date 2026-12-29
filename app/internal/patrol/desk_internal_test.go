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
	"patrol/internal/reviews"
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
		id, err := d.NewIssue(t.Context(), tracker.CategoryBug, tc.text, nil, nil, false)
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

	cid, err := d.CommentIssue(ctx, id, "", nil, notes, false)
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

	if _, err = (desk{p}).CommentIssue(t.Context(), id, " ", nil, nil, false); err == nil {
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

	if _, err = d.CommentIssue(ctx, id, "", nil, []tracker.Blob{{Name: "n.md", Data: []byte("x")}}, false); err == nil {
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

func TestCommentIssueStepAskKeepsFiles(t *testing.T) {
	t.Parallel()

	p, id, ask := commentPatrol(t, "before:code", tracker.StateGroomed, tracker.StateWorking)
	ctx := t.Context()

	_, err := (desk{p}).CommentIssue(ctx, id, "see the note", nil, []tracker.Blob{{Name: "n.md", Data: []byte("x")}}, false)
	noErr(t, err)

	got, err := p.areaRuns().AskByID(ctx, ask)
	if err != nil || got.State != area.AskAnswered {
		t.Fatalf("ask %+v, %v; want answered", got, err)
	}

	arts, err := p.tracker.Artifacts(ctx, id)
	if err != nil || len(arts) != 1 || arts[0].Ask != ask || arts[0].Kind != tracker.ArtDoc {
		t.Fatalf("artifacts %+v, %v; want the doc on the ask", arts, err)
	}

	brief, err := p.tracker.Brief(ctx, id, tracker.RoleSteward)
	if err != nil || !strings.Contains(brief, arts[0].Path) {
		t.Errorf("brief %q does not list %s, %v", brief, arts[0].Path, err)
	}
}

func TestAnswerFileErrorKeepsAskOpen(t *testing.T) {
	t.Parallel()

	shot := []tracker.Blob{{Name: "shot.png", Data: []byte("\x89PNG\r\n\x1a\n")}}

	for name, answer := range map[string]func(context.Context, desk, int64) error{
		"answer": func(ctx context.Context, d desk, ask int64) error {
			return d.Answer(ctx, ask, "Answer", "see", shot, nil)
		},
		"rework": func(ctx context.Context, d desk, ask int64) error {
			return d.AnswerPicked(ctx, ask, "Answer", "see", nil, nil, shot, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			p, id := commentIssue(t)
			ctx := t.Context()

			ask, err := p.tracker.AskUser(ctx, &tracker.Ask{Item: id, Question: "which?",
				Options: []tracker.Option{{Key: "Answer", Label: "reply", Action: tracker.ActReply}}})
			noErr(t, err)

			blocked := filepath.Dir(bus.Dir(p.paths.Work, 1))
			noErr(t, os.MkdirAll(filepath.Dir(blocked), 0o755))
			noErr(t, os.WriteFile(blocked, nil, 0o600))

			if err = answer(ctx, desk{p}, ask); err == nil {
				t.Fatal("answered with no place for the files")
			}

			asks, err := p.tracker.Asks(ctx, id)
			if err != nil || len(asks) != 1 || asks[0].Answered != 0 {
				t.Fatalf("asks %+v, %v; want the ask open", asks, err)
			}

			reply, err := bus.ReplyOf(ctx, p.db, ask)
			if err != nil || reply != 0 {
				t.Errorf("reply %d, %v; want none", reply, err)
			}

			arts, err := p.tracker.Artifacts(ctx, id)
			if err != nil || len(arts) != 0 {
				t.Errorf("artifacts %+v, %v; want none", arts, err)
			}
		})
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
	noErr(t, p.areaRuns().ArmBound(t.Context(), issue, bind))

	return p, issue, ask
}

func TestCommentIssueAnswersLandedAfterLandAsk(t *testing.T) {
	t.Parallel()

	p, id, ask := commentPatrol(t, tracker.BindAfterLand, tracker.StateGroomed, tracker.StateWorking, tracker.StateLanded)
	ctx := t.Context()

	if _, err := (desk{p}).CommentIssue(ctx, id, " applied it ", nil, nil, false); err != nil {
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

	if _, err = (desk{p}).CommentIssue(ctx, id, "applied it", nil, nil, false); err != nil {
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

	if _, err := (desk{p}).CommentIssue(ctx, id, "not now", nil, nil, false); err != nil {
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

	if _, err = (desk{p}).CommentIssue(ctx, id, "this one", nil, nil, false); err != nil {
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

// reviewRepo is a review of an MR in a repo whose main holds a.txt and whose branch adds text to it; `git` runs there.
type reviewRepo struct {
	p          *Patrol
	id         int64
	base, head string
	git        func(args ...string) string
}

func diffReview(t *testing.T, text string) reviewRepo {
	t.Helper()

	p, ctx := pauseTestPatrol(t), t.Context()
	p.tracker = tracker.New(p.db)
	p.paths.Repos = filepath.Join(p.paths.Root, "repos")
	p.reviews = reviews.New(p.paths, nil)
	repo := filepath.Join(p.paths.Repos, "svc")

	noErr(t, os.MkdirAll(repo, 0o750))

	git := func(args ...string) string {
		t.Helper()

		out, err := proc.Git(ctx, repo, append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
		noErr(t, err)

		return out
	}
	commit := func(body string) string {
		noErr(t, os.WriteFile(filepath.Join(repo, "a.txt"), []byte(body), 0o600))
		git("add", "a.txt")
		git("commit", "-q", "-m", "change a")

		return git("rev-parse", "HEAD")
	}

	git("init", "-q")

	base := commit("one\n")
	head := commit("one\n" + text)

	git("reset", "-q", "--hard", base)

	id, err := p.tracker.File(ctx, &tracker.NewItem{Kind: tracker.KindReview, Repo: "svc", Origin: tracker.OriginUser,
		Title: "t"})
	noErr(t, err)
	noErr(t, p.tracker.SetExtra(ctx, id, tracker.RolePatrol, func(x *tracker.Extra) { x.Base = base }))

	_, err = p.db.ExecContext(ctx, `UPDATE item SET mr = ?, sha = ? WHERE id = ?`,
		"https://gitlab.example/g/svc/-/merge_requests/5", head, id)
	noErr(t, err)

	return reviewRepo{p: p, id: id, base: base, head: head, git: git}
}

func TestReviewDiffReadsOnly(t *testing.T) {
	t.Parallel()

	r := diffReview(t, "two\n")
	p, id, base, head, git := r.p, r.id, r.base, r.head, r.git
	index := filepath.Join(p.paths.Repos, "svc", ".git", "index")
	state := func() string {
		raw, err := os.ReadFile(index)
		noErr(t, err)

		return git("rev-parse", "HEAD") + git("for-each-ref") + string(raw) + git("status", "--porcelain")
	}
	read := func(want string) {
		t.Helper()

		was := state()

		d, err := desk{p: p}.ReviewDiff(t.Context(), id)
		noErr(t, err)

		if !strings.Contains(d.Patch, want) || !strings.HasPrefix(base, d.Base) || len(d.Commits) == 0 || d.Truncated {
			t.Errorf("diff %+v, want %q since %s", d, want, base)
		}

		if state() != was {
			t.Error("the read changed the checkout")
		}
	}

	read("+two")

	wt := filepath.Join(p.paths.Repos, "svc", ".claude", "worktrees", "review-5")
	git("worktree", "add", "-q", "--detach", wt, head)
	noErr(t, os.WriteFile(filepath.Join(wt, "a.txt"), []byte("one\nthree\n"), 0o600))

	git("-C", wt, "commit", "-q", "-am", "three")
	read("+three")
}

func TestReviewDiffCut(t *testing.T) {
	t.Parallel()

	r := diffReview(t, strings.Repeat("a long line of the change\n", maxDiff/20))

	d, err := desk{p: r.p}.ReviewDiff(t.Context(), r.id)
	noErr(t, err)

	if len(d.Patch) != maxDiff || !d.Truncated {
		t.Errorf("a patch of %d bytes, truncated %t; want %d and true", len(d.Patch), d.Truncated, maxDiff)
	}
}

func TestReviewDiffUnreadable(t *testing.T) {
	t.Parallel()

	r := diffReview(t, "two\n")
	p, id, d, ctx := r.p, r.id, desk{p: r.p}, t.Context()

	issue, err := p.tracker.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "t"})
	noErr(t, err)

	for _, other := range []int64{issue, 999} {
		if _, err = d.ReviewDiff(ctx, other); !errors.Is(err, tracker.ErrNoItem) {
			t.Errorf("item %d: %v, want no such item", other, err)
		}
	}

	for base, want := range map[string]error{"": errNoReviewBase, strings.Repeat("ab", 20): errNoReviewCommit} {
		noErr(t, p.tracker.SetExtra(ctx, id, tracker.RolePatrol, func(x *tracker.Extra) { x.Base = base }))

		if _, err = d.ReviewDiff(ctx, id); !errors.Is(err, want) || !strings.Contains(err.Error(), base[:min(len(base), shortSHA)]) {
			t.Errorf("base %q: %v, want %v", base, err, want)
		}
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

var routedShipFinding = contract.Finding{Severity: contract.SeverityNit, Path: "c.md", Line: 19, Text: "log it", Routed: "docs"}

// findingsAsk is a part asking Ship with the two findings, then extra.
func findingsAsk(t *testing.T, extra ...contract.Finding) (p *Patrol, id int64) {
	t.Helper()

	p = designPatrol(t)
	p.web = &web.Server{}
	p.sched = scheduler.New(t.Context())
	id, _ = askingPartWith(t, p, slices.Concat(shipFindings, extra))

	return p, id
}

func TestShipPartReworkCarriesTextAndFixFindings(t *testing.T) {
	t.Parallel()

	p, id := findingsAsk(t, routedShipFinding)
	noErr(t, desk{p: p}.ShipPart(t.Context(), id, []string{"anna"}, false, "also add a test", []int{0}, []int{1}, tracker.MRText{}, nil, nil))

	asks, err := p.tracker.Asks(t.Context(), id)
	noErr(t, err)

	a := asks[len(asks)-1]
	if a.AnswerKey != "Rework" || !strings.HasPrefix(a.AnswerText, "also add a test\n\nFix these findings:\n- ") ||
		!strings.Contains(a.AnswerText, "a.go:4 — read once") || strings.Contains(a.AnswerText, "rename") ||
		strings.Contains(a.AnswerText, routedShipFinding.Path) {
		t.Errorf("answer %q %q, want Rework with the text and only the fix finding", a.AnswerKey, a.AnswerText)
	}

	got, err := p.tracker.AcceptedFindings(t.Context(), id)
	noErr(t, err)

	if !slices.Equal(got, shipFindings[1:]) {
		t.Errorf("accepted %+v, want the nit", got)
	}

	required, err := p.tracker.RequiredFindings(t.Context(), id, nil)
	noErr(t, err)

	if !slices.Equal(required, shipFindings[:1]) {
		t.Errorf("required %+v, want the fix pick", required)
	}
}

func TestAnswerPickedReworksALandAsk(t *testing.T) {
	t.Parallel()

	p := designPatrol(t)
	p.web = &web.Server{}
	p.sched = scheduler.New(t.Context())

	id, err := p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo"})
	noErr(t, err)

	landAsk := &tracker.Ask{Item: id, Question: "Land?", Findings: shipFindings,
		Options: []tracker.Option{{Key: "Land", Label: "Land", Action: tracker.ActLand},
			{Key: "Rework", Label: "Rework", Action: tracker.ActReply}}}

	ask, err := p.tracker.AskUser(t.Context(), landAsk)
	noErr(t, err)

	if err = (desk{p: p}).AnswerPicked(t.Context(), ask, "Land", "", []int{0}, nil, nil, nil); err == nil {
		t.Error("picks with the Land option were taken")
	}

	noErr(t, desk{p: p}.AnswerPicked(t.Context(), ask, "Rework", "", []int{0}, nil, nil, nil))

	asks, err := p.tracker.Asks(t.Context(), id)
	noErr(t, err)

	if a := asks[len(asks)-1]; a.AnswerKey != "Rework" || a.AnswerText != "Fix these findings:\n- a.go:4 — read once" || !a.PicksOnly {
		t.Errorf("answer %q %q, picks only %t; want Rework with the fix list alone", a.AnswerKey, a.AnswerText, a.PicksOnly)
	}

	got, err := p.tracker.AcceptedFindings(t.Context(), id)
	noErr(t, err)

	if !slices.Equal(got, shipFindings[1:]) {
		t.Errorf("accepted %+v, want the nit", got)
	}

	for name, c := range map[string]struct {
		text string
		docs []tracker.Blob
	}{
		"typed text":    {text: "also add a test"},
		"attached file": {docs: []tracker.Blob{{Name: "a.txt", Data: []byte("log")}}},
	} {
		landAsk.Item, err = p.tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: name})
		noErr(t, err)

		ask, err = p.tracker.AskUser(t.Context(), landAsk)
		noErr(t, err)
		noErr(t, desk{p: p}.AnswerPicked(t.Context(), ask, "Rework", c.text, []int{0}, nil, nil, c.docs))

		asks, err = p.tracker.Asks(t.Context(), landAsk.Item)
		noErr(t, err)

		if asks[len(asks)-1].PicksOnly {
			t.Errorf("%s: the answer reads as picks only", name)
		}
	}
}

func TestShipPartTextOnlyReworks(t *testing.T) {
	t.Parallel()

	p, id := findingsAsk(t)
	noErr(t, desk{p: p}.ShipPart(t.Context(), id, nil, false, "  rename it first  ", nil, nil, tracker.MRText{}, nil, nil))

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
	noErr(t, desk{p: p}.ShipPart(t.Context(), id, []string{"anna"}, true, "", nil, nil, tracker.MRText{}, nil, nil))

	it, err := p.tracker.Get(t.Context(), id)
	noErr(t, err)

	if !it.Extra.KeepDraft {
		t.Error("the draft choice was not stored")
	}

	other, otherID := findingsAsk(t)
	noErr(t, other.tracker.SetExtra(t.Context(), otherID, tracker.AuthorUser, func(x *tracker.Extra) { x.KeepDraft = true }))
	noErr(t, desk{p: other}.ShipPart(t.Context(), otherID, []string{"anna"}, false, "", nil, nil, tracker.MRText{}, nil, nil))

	it, err = other.tracker.Get(t.Context(), otherID)
	noErr(t, err)

	if it.Extra.KeepDraft {
		t.Error("a ship with the switch off kept the draft")
	}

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
		if err = d.ShipPart(ctx, id, nil, false, "", nil, nil, tracker.MRText{Subject: subject}, nil, nil); err == nil {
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
	noErr(t, d.ShipPart(ctx, id, []string{"anna"}, false, "", nil, nil, tracker.MRText{Description: "- mine"}, nil, nil))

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

	noErr(t, p.tracker.EditMRText(ctx, id, draft, draft, tracker.MRText{NoDescription: true}))

	steps, err = p.tracker.Steps(ctx, id, 0)
	noErr(t, err)

	if o := partflow.MRDraft(steps).Output; o.Subject != "First edit" || o.Description != "" {
		t.Errorf("draft %q %q after a clear", o.Subject, o.Description)
	}

	noErr(t, p.db.QueryRowContext(ctx, `SELECT subject, description FROM mr_text WHERE step = ?`, draft).Scan(&got[2], &got[3]))

	if got[2] != "First edit" || got[3] != "" {
		t.Errorf("mr_text %q after a clear", got)
	}
}

func TestShipPartRefusals(t *testing.T) {
	t.Parallel()

	p, id := findingsAsk(t, routedShipFinding)
	d := desk{p: p}

	for name, c := range map[string]struct {
		fix, accept []int
		docs        []tracker.Blob
	}{
		"out of range":         {nil, []int{0, 3}, nil},
		"a routed fix":         {[]int{2}, nil, nil},
		"picked twice":         {[]int{0}, []int{0, 1}, nil},
		"files without a note": {nil, nil, []tracker.Blob{{Name: "a.md", Data: []byte("x")}}},
	} {
		if err := d.ShipPart(t.Context(), id, nil, false, "", c.fix, c.accept, tracker.MRText{}, nil, c.docs); err == nil {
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
