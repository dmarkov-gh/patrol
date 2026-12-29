package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/app"
	"patrol/internal/area"
	"patrol/internal/card"
	lanes "patrol/internal/checkout/lane"
	"patrol/internal/config"
	"patrol/internal/gate"
	"patrol/internal/issueflow"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/repotest"
	"patrol/internal/session"
	"patrol/internal/store"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

// A symlinked file is proposed where it points.
func TestProposePlaceFollowsLinksAndGit(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}

	writeTree(t, root, map[string]string{".gitignore": "config.yml\nlocal/\n", "local/claude/mcp.json": "{}\n"})

	if err := os.Symlink("local/claude/mcp.json", filepath.Join(root, ".mcp.json")); err != nil {
		t.Fatal(err)
	}

	mcp, err := realFile(filepath.Join(root, ".mcp.json"))
	if rel, ok := under(filepath.Join(root, "local"), mcp); err != nil || !ok || rel != "claude/mcp.json" {
		t.Fatalf(".mcp.json is %s (%v), %q under local/", mcp, err, rel)
	}
}

// -f and --delete are exclusive and one is required; --delete is refused for local/ and the site config.yml.
func TestProposeDeleteFlags(t *testing.T) {
	t.Parallel()

	for _, c := range []*ProposeCmd{
		{Path: "a.md", Why: "w", File: "f", Delete: true},
		{Path: "a.md", Why: "w"},
	} {
		var ee exitError

		if err := c.Run(&Ctx{}); !errors.As(err, &ee) || ee.code != exitUsage || !errors.Is(err, errFileOrDel) {
			t.Errorf("%+v: got %v, want a usage error", c, err)
		}
	}

	root := "/p"

	for _, c := range []struct {
		d    proposal.Draft
		want error
	}{
		{proposal.Draft{Target: proposal.Local, Root: "/p/local", Path: "claude/a.md"}, errNoDelete},
		{proposal.Draft{Target: proposal.Plain, Root: root, Path: proposal.ConfigFile}, errNoDelete},
		{proposal.Draft{Target: proposal.Plain, Root: root, Path: "other.yml"}, nil},
		{proposal.Draft{Target: proposal.Plain, Root: "/q", Path: proposal.ConfigFile}, nil},
		{proposal.Draft{Target: proposal.Lane, Root: "/p/lane", Path: ".claude/x.md"}, nil},
	} {
		if err := deleteRefused(&c.d, root); !errors.Is(err, c.want) {
			t.Errorf("%+v: got %v, want %v", c.d, err, c.want)
		}
	}
}

// builtApp is a real app over a temp dir, as the CLI builds it.
func builtApp(t *testing.T) (*Ctx, *app.App) {
	t.Helper()

	example, err := os.ReadFile(repotest.Path(config.ExampleName))
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	body := strings.NewReplacer(
		"repos: ../repos", "repos: "+filepath.Join(dir, "repos"),
		"db: .run/patrol.db", "db: "+filepath.Join(dir, "db"),
	).Replace(string(example))

	cfg := filepath.Join(dir, "config.yml")
	if err = os.WriteFile(cfg, []byte(body), 0o600); err != nil { //nolint:gosec // test file in a temp dir
		t.Fatal(err)
	}

	err = store.Migrate(t.Context(), &paths.Paths{DB: filepath.Join(dir, "db")}, t.TempDir(), "test")
	if err != nil {
		t.Fatal(err)
	}

	k := &Ctx{Context: t.Context(), Root: filepath.Join(dir, "root"), Parser: config.Load(cfg)}
	t.Cleanup(func() { _ = k.Close() })

	a, err := k.App()
	if err != nil {
		t.Fatal(err)
	}

	return k, a
}

func TestProposeDeleteStoresAProposal(t *testing.T) {
	t.Setenv(session.Env, "")

	k, a := builtApp(t)

	lane := issueflow.LaneDir(a.Paths.Work, 7)

	addLinkedLane(t, a.Paths.Root, lane)

	held := []string{
		".claude/agents/x.md", "ui/CLAUDE.md", "Makefile", "app/x.mk", ".gitlab-ci.yml",
		"sub/CLAUDE.local.md", "sub/.claude/x",
	}

	for _, rel := range held {
		writeTree(t, lane, map[string]string{rel: "x\n"})

		if _, err := lanes.Path(gate.DefaultConfig(), lane, rel); !errors.Is(err, errUsage) ||
			!strings.Contains(err.Error(), "propose PATH --delete") {
			t.Fatalf("worktree rm %s: %v, want a refusal naming propose --delete", rel, err)
		}

		proposeLaneDelete(t, k, a, lane, rel)
	}
}

// proposeLaneDelete proposes to delete rel of issue 7's lane and checks the waiting proposal leaves the file.
func proposeLaneDelete(t *testing.T, k *Ctx, a *app.App, lane, rel string) {
	t.Helper()

	file := filepath.Join(lane, filepath.FromSlash(rel))

	if err := (&ProposeCmd{Path: file, Delete: true, Why: "w", Issue: 7}).Run(k); err != nil {
		t.Fatal(err)
	}

	list, err := a.Proposals.List(t.Context(), proposal.Filter{Issue: 7})
	if err != nil || !slices.ContainsFunc(list, func(p *proposal.Proposal) bool {
		return p.State == proposal.Waiting && p.Target == proposal.Lane && p.Path == rel && p.Deletes()
	}) {
		t.Fatalf("proposals of %s: %v %v", rel, list, err)
	}

	if _, err = os.Stat(file); err != nil {
		t.Fatalf("the file is gone: %v", err)
	}
}

func TestProposalApplyFromOwnTerminal(t *testing.T) {
	t.Parallel()

	_, a := builtApp(t)
	ctx := t.Context()

	writeTree(t, a.Paths.Root, map[string]string{"notes.txt": "old\n"})

	pr, err := a.Proposals.Add(ctx, &proposal.Draft{Author: "DEMO-1", Task: "DEMO-1", Target: proposal.Plain, Root: a.Paths.Root,
		Path: "notes.txt", Why: "test", Data: []byte("new\n")})
	noErr(t, err)

	id := strconv.FormatInt(pr.ID, 10)

	if serr := runCaller(ctx, t, a, &caller{session: "item:7:deputy:1"}, &terminal{tty: true}, "proposal", "apply", id); serr == nil {
		t.Error("a session applied a proposal")
	}

	if got, gerr := a.Proposals.Get(ctx, pr.ID); gerr != nil || got.State != proposal.Open || got.AgreedAt != 0 {
		t.Errorf("after a session's apply: %+v %v, want it open without a consent", got, gerr)
	}

	noErr(t, runOwn(t, a, "proposal", "apply", id))

	if data, rerr := os.ReadFile(filepath.Join(a.Paths.Root, "notes.txt")); rerr != nil || string(data) != "new\n" {
		t.Errorf("the file: %q %v", data, rerr)
	}

	if got, gerr := a.Proposals.Get(ctx, pr.ID); gerr != nil || got.State != proposal.Applied {
		t.Errorf("the proposal: %+v %v", got, gerr)
	}
}

// An applied proposal shows what it wrote, not the file's later lines as removed.
func TestProposalShowApplied(t *testing.T) { //nolint:paralleltest // captureStdout swaps os.Stdout
	k, a := builtApp(t)
	ctx := t.Context()

	writeTree(t, a.Paths.Root, map[string]string{"notes.txt": "old\n"})

	pr, err := a.Proposals.Add(ctx, &proposal.Draft{Author: "DEMO-1", Task: "DEMO-1", Target: proposal.Plain, Root: a.Paths.Root,
		Path: "notes.txt", Why: "test", Data: []byte("new\n")})
	noErr(t, err)

	_, err = a.Proposals.Apply(ctx, pr.ID, pr.Base, proposal.Hooks{})
	noErr(t, err)
	writeTree(t, a.Paths.Root, map[string]string{"notes.txt": "new\nlater\n"})

	out := captureStdout(t, func() { noErr(t, (&ProposalShow{ID: pr.ID}).Run(k)) })
	if !strings.Contains(out, "-old") || !strings.Contains(out, "+new") || strings.Contains(out, "later") {
		t.Errorf("show printed %s", out)
	}
}

func TestProposalWithdrawTakesALaneProposal(t *testing.T) {
	t.Setenv(session.Env, "")

	k, a := builtApp(t)
	lane := issueflow.LaneDir(a.Paths.Work, 7)

	addLinkedLane(t, a.Paths.Root, lane)
	writeTree(t, lane, map[string]string{"Makefile": "x\n"})
	proposeLaneDelete(t, k, a, lane, "Makefile")

	list, err := a.Proposals.List(t.Context(), proposal.Filter{Issue: 7})
	if err != nil || len(list) != 1 {
		t.Fatalf("proposals %v %v", list, err)
	}

	if err = (&ProposalWithdraw{ID: list[0].ID, Issue: 7}).Run(k); err != nil {
		t.Fatal(err)
	}

	got, err := a.Proposals.Get(t.Context(), list[0].ID)
	if err != nil || got.State != proposal.Rejected {
		t.Fatalf("proposal %+v %v", got, err)
	}
}

const guardedPath = ".claude/agents/x.md"

// guardedLane is an issue's lane whose guardedPath main moves under it.
type guardedLane struct {
	t    *testing.T
	k    *Ctx
	a    *app.App
	id   int64
	lane string
	file string
}

// onMain commits text to guardedPath on main and moves the lane there.
func (g *guardedLane) onMain(text string) {
	g.t.Helper()

	root := g.a.Paths.Root
	writeTree(g.t, root, map[string]string{guardedPath: text})

	for _, args := range [][]string{
		{"-C", root, "add", "--", guardedPath},
		{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
			"commit", "-q", "-m", "main"},
		{"-C", g.lane, "reset", "-q", "--hard", "main"},
	} {
		if out, err := exec.CommandContext(g.t.Context(), "git", args...).CombinedOutput(); err != nil {
			g.t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

// propose proposes text for guardedPath and returns how many proposals are stored after it.
func (g *guardedLane) propose(text string, dropMain bool) (int, error) {
	g.t.Helper()
	writeTree(g.t, filepath.Dir(g.file), map[string]string{filepath.Base(g.file): text})

	err := (&ProposeCmd{Path: filepath.Join(g.lane, guardedPath), File: g.file, Why: "w", Issue: g.id,
		DropMain: dropMain}).Run(g.k)

	list, lerr := g.a.Proposals.List(g.t.Context(), proposal.Filter{Issue: g.id, States: allStates()})
	if lerr != nil {
		g.t.Fatal(lerr)
	}

	return len(list), err
}

// wantRefused says the stale text is a usage error that stores nothing past the first proposal and keeps the draft.
func (g *guardedLane) wantRefused(text string) {
	g.t.Helper()

	var ee exitError

	n, err := g.propose(text, false)
	if !errors.As(err, &ee) || ee.code != exitUsage || n != 1 {
		g.t.Fatalf("a stale draft: %v, %d stored", err, n)
	}

	for _, want := range []string{"added by main", "--drop-main", filepath.Join(g.lane, guardedPath)} {
		if !strings.Contains(err.Error(), want) {
			g.t.Errorf("the refusal %q lacks %q", err, want)
		}
	}

	if _, serr := os.Stat(g.file); serr != nil {
		g.t.Fatalf("the draft is gone: %v", serr)
	}
}

// A draft made before main added lines to its file is refused; --drop-main stores it and posts the lines.
func TestProposeRefusesDraftDroppingMainLines(t *testing.T) {
	t.Setenv(session.Env, "")

	k, a := builtApp(t)
	id := fileIssue(t, a, tracker.OriginUser)
	g := &guardedLane{t: t, k: k, a: a, id: id, lane: issueflow.LaneDir(a.Paths.Work, id),
		file: filepath.Join(a.Paths.Work, "issues", "drafts", "x.md")}

	addLinkedLane(t, a.Paths.Root, g.lane)
	g.onMain("one\n")

	if _, err := g.propose("one\nmine\n", false); err != nil {
		t.Fatal(err)
	}

	g.onMain("one\nadded by main\n")

	g.wantRefused("one\nmine\n")

	n, err := g.propose("one\nadded by main\nmine\n", false)
	if err != nil || n != 2 {
		t.Fatalf("a draft keeping the lines: %v, %d stored", err, n)
	}

	if n, err = g.propose("one\nother\n", true); err != nil || n != 3 {
		t.Fatalf("--drop-main: %v, %d stored", err, n)
	}

	cs, err := a.Tracker.Comments(t.Context(), id)
	if err != nil || len(cs) != 1 || !strings.Contains(cs[0].Body, "added by main") {
		t.Fatalf("comments %+v %v", cs, err)
	}
}

// copyEnv is a user proposer with a tracked local/ file, an untracked one and the site config.yml.
func copyEnv(t *testing.T) (k *Ctx, a *app.App, issue int64) {
	t.Helper()
	t.Setenv(session.Env, "")

	k, a = builtApp(t)
	issue = fileIssue(t, a, tracker.OriginUser)

	writeTree(t, a.Paths.Local, map[string]string{"tracked.yaml": "a: 1\nb: 2\n", "run.sh": "#!/bin/sh\n", "loose.yaml": "x\n"})
	noErr(t, os.Chmod(filepath.Join(a.Paths.Local, "run.sh"), 0o755))
	writeTree(t, a.Paths.Root, map[string]string{"config.yml": "site: 1\n", "other.txt": "o\n"})

	for _, args := range [][]string{
		{"init", "-q", "-b", "main", a.Paths.Local},
		{"-C", a.Paths.Local, "add", "tracked.yaml", "run.sh"},
		{"-C", a.Paths.Local, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "init"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}

	return k, a, issue
}

// copiesMatch copies three tracked files into drafts and checks bytes and exec bit.
func copiesMatch(t *testing.T, k *Ctx, a *app.App, issue int64, drafts string) {
	t.Helper()

	for _, c := range []struct{ path, draft, want string }{
		{filepath.Join(a.Paths.Local, "tracked.yaml"), filepath.Join(drafts, "a", "t.yaml"), "a: 1\nb: 2\n"},
		{filepath.Join(a.Paths.Local, "run.sh"), filepath.Join(drafts, "run.sh"), "#!/bin/sh\n"},
		{filepath.Join(a.Paths.Root, "config.yml"), filepath.Join(drafts, "config.yml"), "site: 1\n"},
	} {
		if err := (&ProposeCmd{Path: c.path, File: c.draft, Copy: true, Issue: issue}).Run(k); err != nil {
			t.Fatalf("copy %s: %v", c.path, err)
		}

		got, err := os.ReadFile(c.draft)
		src, _ := os.Stat(c.path)
		dst, derr := os.Stat(c.draft)

		if err != nil || derr != nil || string(got) != c.want || dst.Mode()&0o111 != src.Mode()&0o111 {
			t.Errorf("draft %s: %q %v %v, want %q with the source's exec bit", c.draft, got, err, derr, c.want)
		}
	}
}

func TestProposeCopy(t *testing.T) { //nolint:paralleltest // copyEnv sets the session env
	k, a, issue := copyEnv(t)
	drafts := filepath.Join(a.Paths.Work, "issues")

	copiesMatch(t, k, a, issue, drafts)

	if list, err := a.Proposals.List(t.Context(), proposal.Filter{States: allStates()}); err != nil || len(list) != 0 {
		t.Errorf("proposals %v %v after copying, want none", list, err)
	}

	edited := filepath.Join(drafts, "a", "t.yaml")
	noErr(t, os.WriteFile(edited, []byte("a: 1\nb: 3\n"), 0o600))

	if err := (&ProposeCmd{Path: filepath.Join(a.Paths.Local, "tracked.yaml"), File: edited, Why: "b", Issue: issue}).Run(k); err != nil {
		t.Fatalf("propose the edited draft: %v", err)
	}

	if list, err := a.Proposals.List(t.Context(), proposal.Filter{States: allStates()}); err != nil || len(list) != 1 {
		t.Errorf("proposals %v %v, want the edited draft's", list, err)
	}
}

func TestProposeCopyRefused(t *testing.T) { //nolint:paralleltest // copyEnv sets the session env
	k, a, issue := copyEnv(t)
	drafts := filepath.Join(a.Paths.Work, "issues")
	outside := filepath.Join(t.TempDir(), "x.yaml")
	noErr(t, os.MkdirAll(drafts, 0o755))
	noErr(t, os.WriteFile(filepath.Join(drafts, "taken.yaml"), []byte("keep"), 0o600))
	noErr(t, os.Symlink(outside, filepath.Join(drafts, "link.yaml")))

	tracked := filepath.Join(a.Paths.Local, "tracked.yaml")

	for name, c := range map[string]*ProposeCmd{
		"untracked local file":  {Path: filepath.Join(a.Paths.Local, "loose.yaml"), File: filepath.Join(drafts, "d1.yaml")},
		"file outside git":      {Path: filepath.Join(a.Paths.Root, "other.txt"), File: filepath.Join(drafts, "d2.txt")},
		"missing source":        {Path: filepath.Join(a.Paths.Local, "gone.yaml"), File: filepath.Join(drafts, "d3.yaml")},
		"destination outside":   {Path: tracked, File: outside},
		"existing destination":  {Path: tracked, File: filepath.Join(drafts, "taken.yaml")},
		"symlinked destination": {Path: tracked, File: filepath.Join(drafts, "link.yaml")},
		"protected name":        {Path: tracked, File: filepath.Join(drafts, "CLAUDE.md")},
		"makefile name":         {Path: tracked, File: filepath.Join(drafts, "rules.mk")},
		"with delete":           {Path: tracked, File: filepath.Join(drafts, "d4.yaml"), Delete: true},
		"without -f":            {Path: tracked},
	} {
		c.Copy, c.Issue = true, issue

		if err := c.Run(k); err == nil {
			t.Errorf("%s: copied", name)
		}
	}

	for _, gone := range []string{outside, filepath.Join(drafts, "d1.yaml"), filepath.Join(drafts, "d2.txt"), filepath.Join(drafts, "d3.yaml"),
		filepath.Join(drafts, "CLAUDE.md"), filepath.Join(drafts, "rules.mk"), filepath.Join(drafts, "d4.yaml")} {
		if _, err := os.Lstat(gone); err == nil {
			t.Errorf("%s was written", gone)
		}
	}

	if got, _ := os.ReadFile(filepath.Join(drafts, "taken.yaml")); string(got) != "keep" {
		t.Errorf("an existing draft was overwritten: %q", got)
	}

	var ee exitError
	if err := (&ProposeCmd{Path: tracked, File: filepath.Join(drafts, "d5.yaml"), Issue: issue}).Run(k); !errors.As(err, &ee) || !errors.Is(err, errNeedWhy) {
		t.Errorf("a propose without -m and without --copy: %v", err)
	}
}

func TestProposeRefusesChezmoiFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(session.Env, "")

	k, a := builtApp(t)
	issue := fileIssue(t, a, tracker.OriginUser)
	log := filepath.Join(t.TempDir(), "calls")
	k.Context = testkit.FakeBin(k.Context, t, "chezmoi", "#!/bin/sh\necho \"$@\" >> "+log+"\n"+
		"case \"$*\" in\n*broken*) echo boom >&2; exit 1 ;;\n*owned*) echo one ;;\nesac\n")

	claude, draft := filepath.Join(home, ".claude"), filepath.Join(a.Paths.Work, "issues", "d.json")
	writeTree(t, claude, map[string]string{"owned.json": "{}\n", "free.json": "{}\n", "broken.json": "{}\n"})
	writeTree(t, a.Paths.Root, map[string]string{proposal.ConfigFile: "x: 1\n"})

	link := filepath.Join(a.Paths.Root, "link.json")
	noErr(t, os.Symlink(filepath.Join(claude, "owned.json"), link))

	for _, c := range []struct {
		path, want string
		del, asks  bool
	}{
		{path: filepath.Join(claude, "owned.json"), want: "chezmoi source", asks: true},
		{path: filepath.Join(claude, "owned.json"), want: "chezmoi source", del: true, asks: true},
		{path: link, want: "chezmoi source", asks: true},
		{path: filepath.Join(claude, "broken.json"), want: "boom", asks: true},
		{path: filepath.Join(claude, "free.json"), asks: true},
		{path: filepath.Join(a.Paths.Root, proposal.ConfigFile)},
	} {
		noErr(t, os.RemoveAll(log))
		writeTree(t, filepath.Dir(draft), map[string]string{"d.json": "{\"a\": 1}\n"})

		cmd := &ProposeCmd{Path: c.path, File: draft, Why: "w", Issue: issue}
		if c.del {
			cmd.File, cmd.Delete = "", true
		}

		err := cmd.Run(k)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", c.path, err, c.want)
		}

		if _, serr := os.Stat(log); (serr == nil) != c.asks {
			t.Errorf("%s: chezmoi was asked: %v, want %v", c.path, serr == nil, c.asks)
		}
	}

	if list, err := a.Proposals.List(t.Context(), proposal.Filter{Issue: issue}); err != nil || len(list) != 2 {
		t.Errorf("proposals %v %v, want those of free.json and config.yml", list, err)
	}
}

// addLinkedLane makes root a repo and lane a worktree of it.
func addLinkedLane(t *testing.T, root, lane string) {
	t.Helper()

	for _, args := range [][]string{
		{"init", "-q", "-b", "main", root},
		{"-C", root, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false",
			"commit", "-q", "--allow-empty", "-m", "init"},
		{"-C", root, "worktree", "add", "-q", "-b", "lane", lane},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

func fileIssue(t *testing.T, a *app.App, origin string) int64 {
	t.Helper()

	id, err := a.Tracker.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryFriction, Origin: origin, Title: origin})
	if err != nil {
		t.Fatal(err)
	}

	return id
}

// An area run proposes for an issue from a file in its own _work/team/NAME/ and nowhere else.
func TestProposeArea(t *testing.T) {
	t.Setenv(session.Env, "area:steward:3")

	k, a := builtApp(t)

	mine := filepath.Join(a.Paths.Work, "team", "steward")
	other := filepath.Join(a.Paths.Work, "team", "guard")

	writeTree(t, mine, map[string]string{"c.yml": "x: 1\n"})
	writeTree(t, other, map[string]string{"c.yml": "x: 2\n"})

	conf := filepath.Join(a.Paths.Root, proposal.ConfigFile)

	own, foreign := fileIssue(t, a, tracker.OriginArea+"steward"), fileIssue(t, a, tracker.OriginUser)

	for _, c := range []struct {
		cmd  ProposeCmd
		want error
	}{
		{ProposeCmd{Path: conf, File: filepath.Join(mine, "c.yml"), Why: "w"}, errAreaIssue},
		{ProposeCmd{Path: conf, File: filepath.Join(mine, "c.yml"), Why: "w", Issue: foreign}, errAreaOwn},
		{ProposeCmd{Path: conf, File: filepath.Join(mine, "c.yml"), Why: "w", Issue: 999}, errAreaOwn},
		{ProposeCmd{Path: conf, Delete: true, Why: "w", Issue: own}, errAreaDelete},
	} {
		if err := c.cmd.Run(k); !errors.Is(err, c.want) {
			t.Errorf("%+v: got %v, want %v", c.cmd, err, c.want)
		}
	}

	var ee exitError
	if err := (&ProposeCmd{Path: conf, File: filepath.Join(other, "c.yml"), Why: "w", Issue: own}).Run(k); !errors.As(err, &ee) || ee.code != exitUsage {
		t.Errorf("another agent's file: got %v, want a usage error", err)
	}

	if err := (&ProposeCmd{Path: conf, File: filepath.Join(mine, "c.yml"), Why: "w", Issue: own}).Run(k); err != nil {
		t.Fatal(err)
	}

	list, err := a.Proposals.List(t.Context(), proposal.Filter{Issue: own})
	if err != nil || len(list) != 1 || list[0].Author != "area:steward:3" || list[0].Path != proposal.ConfigFile {
		t.Fatalf("proposals %+v %v", list, err)
	}

	writeTree(t, a.Paths.Local, map[string]string{"claude/settings.json": "{}\n"})

	if err = (&ProposeCmd{Path: filepath.Join(a.Paths.Local, "claude", "settings.json"), File: filepath.Join(mine, "c.yml"), Why: "w", Issue: own}).Run(k); err != nil {
		t.Fatalf("local/ file: %v", err)
	}

	if list, err = a.Proposals.List(t.Context(), proposal.Filter{Issue: own}); err != nil || len(list) != 2 {
		t.Fatalf("proposals %+v %v", list, err)
	}
}

// An area run copies and proposes a file in local/ or outside git, and is refused one in an issue worktree.
func TestProposeAreaTargets(t *testing.T) {
	t.Setenv(session.Env, "area:steward:3")

	k, a := builtApp(t)

	mine := filepath.Join(a.Paths.Work, "team", "steward")
	writeTree(t, mine, map[string]string{"c.yml": "x: 1\n"})
	writeTree(t, a.Paths.Local, map[string]string{"claude/settings.json": "{}\n"})
	writeTree(t, a.Paths.Repos, map[string]string{"doc.yaml": "y: 0\n"})

	own := fileIssue(t, a, tracker.OriginArea+"steward")
	lane := issueflow.LaneDir(a.Paths.Work, own)

	gitIn(t, a.Paths.Root, "init", "-q", "-b", "main")
	gitIn(t, a.Paths.Root, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "x")
	gitIn(t, a.Paths.Root, "worktree", "add", "-q", "-b", "i1", lane)
	writeTree(t, lane, map[string]string{"CLAUDE.md": "x\n"})

	local, plain, inLane := filepath.Join(a.Paths.Local, "claude", "settings.json"), filepath.Join(a.Paths.Repos, "doc.yaml"), filepath.Join(lane, "CLAUDE.md")

	for i, p := range []string{local, plain} {
		draft := filepath.Join(mine, "copy"+strconv.Itoa(i)+".yml")

		if err := (&ProposeCmd{Path: p, File: draft, Copy: true, Issue: own}).Run(k); err != nil {
			t.Fatalf("copy %s: %v", p, err)
		}

		if _, err := os.Stat(draft); err != nil {
			t.Errorf("copy %s: no draft: %v", p, err)
		}
	}

	if err := (&ProposeCmd{Path: plain, File: filepath.Join(mine, "c.yml"), Why: "w", Issue: own}).Run(k); err != nil {
		t.Fatalf("file outside git: %v", err)
	}

	for _, c := range []ProposeCmd{
		{Path: inLane, File: filepath.Join(mine, "c.yml"), Why: "w", Issue: own},
		{Path: inLane, File: filepath.Join(mine, "copy2.yml"), Copy: true, Issue: own},
	} {
		if err := c.Run(k); !errors.Is(err, errAreaTarget) {
			t.Errorf("%+v: got %v, want errAreaTarget", c, err)
		}
	}
}

// An area run proposes for another's issue when it holds an open check on it, and the proposal is Open.
func TestProposeAreaOnCheckedIssue(t *testing.T) {
	t.Setenv(session.Env, "area:steward:3")

	k, a := builtApp(t)

	mine := filepath.Join(a.Paths.Work, "team", "steward")
	writeTree(t, mine, map[string]string{"c.yml": "x: 1\n"})

	conf := filepath.Join(a.Paths.Root, proposal.ConfigFile)
	foreign := fileIssue(t, a, tracker.OriginUser)

	for _, to := range []tracker.State{tracker.StateGroomed, tracker.StateWorking, tracker.StateLanded} {
		if err := a.Tracker.SetState(t.Context(), foreign, tracker.RolePatrol, to, tracker.Waiting{}); err != nil {
			t.Fatal(err)
		}
	}

	cmd := &ProposeCmd{Path: conf, File: filepath.Join(mine, "c.yml"), Why: "w", Issue: foreign}

	if err := cmd.Run(k); !errors.Is(err, errAreaOwn) {
		t.Fatalf("no check: got %v", err)
	}

	runs := &area.Runs{DB: a.DB, Now: time.Now}
	if _, err := runs.AddItemCheck(t.Context(), foreign, 0, tracker.RoleSteward, &tracker.StepAsk{Text: "look", Bind: tracker.BindAfterLand}); err != nil {
		t.Fatal(err)
	}

	if err := cmd.Run(k); err != nil {
		t.Fatal(err)
	}

	list, err := a.Proposals.List(t.Context(), proposal.Filter{Issue: foreign})
	if err != nil || len(list) != 1 || list[0].State != proposal.Open {
		t.Fatalf("proposals %+v %v", list, err)
	}
}

// git tells a committed file from an ignored one, and a file outside any repo.
func TestProposeGitTop(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", root).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}

	writeTree(t, root, map[string]string{".gitignore": "config.yml\n"})

	ctx := t.Context()

	if top, ignored := gitTop(ctx, filepath.Join(root, "config.yml")); !same(top, root) || !ignored {
		t.Fatalf("config.yml: top %q ignored %v", top, ignored)
	}

	if top, ignored := gitTop(ctx, filepath.Join(root, "new", "Makefile")); !same(top, root) || ignored {
		t.Fatalf("a new tracked file: top %q ignored %v", top, ignored)
	}

	if top, _ := gitTop(ctx, filepath.Join(t.TempDir(), "x.json")); top != "" {
		t.Fatalf("outside git: %q", top)
	}
}

// A part coder's drafts dir lies under the card dir propose reads; the hook hands it to coder sessions of a task only.
func TestPartDraftsUnderProposeDir(t *testing.T) {
	t.Parallel()

	work := t.TempDir()
	drafts := tracker.PartDrafts(work, "K-1", 5)
	writeTree(t, drafts, map[string]string{"a.md": "x"})

	draft, err := realFile(filepath.Join(drafts, "a.md"))
	if err != nil {
		t.Fatal(err)
	}

	if rel, ok := under((&proposer{task: "K-1"}).drafts(work), draft); !ok || rel != "proposed-5/a.md" {
		t.Errorf("draft is %q under the card dir (%v), want proposed-5/a.md", rel, ok)
	}

	for _, c := range []struct {
		name string
		s    *session.Session
		want string
	}{
		{"item:5:coder:1", &session.Session{Task: "K-1"}, drafts},
		{"item:5:reviewer:1", &session.Session{Task: "K-1"}, ""},
		{"item:5:coder:1", &session.Session{}, ""},
		{"item:5:coder:1", nil, ""},
		{"K-1", &session.Session{Task: "K-1"}, ""},
	} {
		if got := draftsOf(work, c.name, c.s); got != c.want {
			t.Errorf("draftsOf(%q, %+v) = %q, want %q", c.name, c.s, got, c.want)
		}
	}
}

// The hook hands an issue coder its lane for the gate's lane git rules; a part's step and any other role get none.
func TestLaneOf(t *testing.T) {
	t.Parallel()

	work := t.TempDir()

	for _, c := range []struct {
		name string
		s    *session.Session
		want string
	}{
		{"item:5:coder:1", nil, issueflow.LaneDir(work, 5)},
		{"item:5:coder:1", &session.Session{Task: "K-1"}, ""},
		{"item:5:reviewer:1", nil, ""},
		{"K-1", nil, ""},
	} {
		if got := laneOf(work, c.name, c.s); got != c.want {
			t.Errorf("laneOf(%q, %+v) = %q, want %q", c.name, c.s, got, c.want)
		}
	}
}

// The hook hands a designer's chat the ui dir of its open run's sketch; a chat without a sketch and any other role get none.
func TestSketchOf(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	ctx, work := t.Context(), a.Paths.Work

	run, err := (&area.Runs{DB: a.DB, Now: time.Now}).Start(ctx, "designer", area.KindChat, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := sketchOf(ctx, a.DB, work, "chat-agent-designer"); got != "" {
		t.Errorf("a chat run without a worktree: %q", got)
	}

	writeTree(t, work, map[string]string{"issues/lanes/s" + strconv.FormatInt(run.ID, 10) + "/.git": "gitdir: x\n"})

	want := filepath.Join(issueflow.SketchDir(work, run.ID), "ui")

	for name, got := range map[string]string{
		"chat-agent-designer": sketchOf(ctx, a.DB, work, "chat-agent-designer"),
		"chat-agent-keeper":   sketchOf(ctx, a.DB, work, "chat-agent-keeper"),
		"area:designer:1":     sketchOf(ctx, a.DB, work, "area:designer:1"),
		"K-1":                 sketchOf(ctx, a.DB, work, "K-1"),
		"no db":               sketchOf(ctx, nil, work, "chat-agent-designer"),
	} {
		if name == "chat-agent-designer" != (got == want) || name != "chat-agent-designer" && got != "" {
			t.Errorf("sketchOf(%s) = %q, want %q for the designer's chat only", name, got, want)
		}
	}
}

// The designer's chat on an issue's lane gets that lane's ui dir, not a sketch worktree of its run.
func TestSketchOfIssueLane(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	ctx, work := t.Context(), a.Paths.Work
	runs := &area.Runs{DB: a.DB, Now: time.Now}

	run, err := runs.Start(ctx, "designer", area.KindChat, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	if err = runs.SetItem(ctx, run.ID, 592); err != nil {
		t.Fatal(err)
	}

	writeTree(t, work, map[string]string{"issues/lanes/s" + strconv.FormatInt(run.ID, 10) + "/.git": "gitdir: x\n"})

	if got := sketchOf(ctx, a.DB, work, "chat-agent-designer"); got != "" {
		t.Errorf("a run's own sketch dir for an issue sketch: %q", got)
	}

	writeTree(t, work, map[string]string{"issues/lanes/i592/.git": "gitdir: x\n"})

	if got, want := sketchOf(ctx, a.DB, work, "chat-agent-designer"), filepath.Join(issueflow.LaneDir(work, 592), "ui"); got != want {
		t.Errorf("sketchOf = %q, want %q", got, want)
	}
}

func TestCheckSketchResultIssue(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	issue := &area.Run{ID: 3, Area: "designer", Kind: area.KindChat, Item: 592}

	if err := checkSketchResult(a, issue, "Hero drawn.\nTwo lines."); err != nil {
		t.Errorf("a report-only result of an issue sketch: %v", err)
	}

	if err := checkSketchResult(a, issue, " \n"); err == nil {
		t.Error("an empty result of an issue sketch was accepted")
	}

	writeTree(t, a.Paths.Work, map[string]string{"issues/lanes/s3/.git": "gitdir: x\n"})

	idea := &area.Run{ID: 3, Area: "designer", Kind: area.KindChat}

	if err := checkSketchResult(a, idea, "Hero drawn.\nTwo lines."); err == nil {
		t.Error("an idea sketch took a result without a title and Done when")
	}

	if err := checkSketchResult(a, idea, "Hero\n\nDone when:\n- it shows\n\nHero drawn.\nTwo lines."); err != nil {
		t.Errorf("an idea sketch refused a full result: %v", err)
	}
}

// The coder's chat on its run's worktree gets that worktree as its tree and no sketch; the designer's keeps its ui dir.
func TestChatTreeOf(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	ctx, work := t.Context(), a.Paths.Work
	runs := &area.Runs{DB: a.DB, Now: time.Now}

	coder, err := runs.Start(ctx, "coder", area.KindChat, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	designer, err := runs.Start(ctx, "designer", area.KindChat, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := chatTreeOf(ctx, a.DB, work, "chat-agent-coder"); got != "" {
		t.Errorf("a coder chat without a worktree: %q", got)
	}

	for _, id := range []int64{coder.ID, designer.ID} {
		writeTree(t, work, map[string]string{"issues/lanes/s" + strconv.FormatInt(id, 10) + "/.git": "gitdir: x\n"})
	}

	if got, want := chatTreeOf(ctx, a.DB, work, "chat-agent-coder"), issueflow.SketchDir(work, coder.ID); got != want {
		t.Errorf("chatTreeOf(coder) = %q, want %q", got, want)
	}

	if got := sketchOf(ctx, a.DB, work, "chat-agent-coder"); got != "" {
		t.Errorf("the coder's worktree chat is held to a sketch: %q", got)
	}

	if got := chatTreeOf(ctx, a.DB, work, "chat-agent-designer"); got != "" {
		t.Errorf("the designer's sketch got a tree: %q", got)
	}

	if got, want := sketchOf(ctx, a.DB, work, "chat-agent-designer"), filepath.Join(issueflow.SketchDir(work, designer.ID), "ui"); got != want {
		t.Errorf("sketchOf(designer) = %q, want %q", got, want)
	}
}

// The coder's open chat run launched on REPOS trees gives them as its trees; a worktree or another agent's run gives none.
func TestChatTreesOf(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	a.Paths.Repos = t.TempDir()
	ctx := t.Context()
	runs := &area.Runs{DB: a.DB, Now: time.Now}

	coder, err := runs.Start(ctx, "coder", area.KindChat, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	if got := chatTreesOf(ctx, a.DB, a.Paths, "chat-agent-coder"); got != nil {
		t.Errorf("a coder chat without trees: %v", got)
	}

	if err = runs.SetSketch(ctx, coder.ID, " --worktree _work/issues/lanes/s1"); err != nil {
		t.Fatal(err)
	}

	if got := chatTreesOf(ctx, a.DB, a.Paths, "chat-agent-coder"); got != nil {
		t.Errorf("a worktree chat got repos trees: %v", got)
	}

	dirs := []string{filepath.Join(a.Paths.Repos, "x", ".claude", "worktrees", "c-1"), filepath.Join(a.Paths.Repos, "g", "y", ".claude", "worktrees", "c-1")}
	if err = runs.SetSketch(ctx, coder.ID, tasks.ChatTreesWords(append(slices.Clone(dirs), "/elsewhere/.claude/worktrees/c-1"))); err != nil {
		t.Fatal(err)
	}

	if got := chatTreesOf(ctx, a.DB, a.Paths, "chat-agent-coder"); !slices.Equal(got, dirs) {
		t.Errorf("chatTreesOf = %v, want %v", got, dirs)
	}

	if got := chatTreesOf(ctx, a.DB, a.Paths, "chat-agent-designer"); got != nil {
		t.Errorf("the designer's chat got trees: %v", got)
	}
}

// reposChatApp is a steward app with checkout x of a bare origin under REPOS and the coder's repos chat open on c-1.
func reposChatApp(t *testing.T) (a *app.App, run area.Run) {
	t.Helper()

	a = stewardApp(t, "")
	a.Paths.Repos = filepath.Join(t.TempDir(), "repos")
	a.Tasks = tasks.New(a.Paths, a.DB, a.Sessions, nil, card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, a.Paths, a.DB))
	ctx := t.Context()

	origin, x := filepath.Join(t.TempDir(), "x.git"), filepath.Join(a.Paths.Repos, "x")
	gitIn(t, filepath.Dir(origin), "init", "-q", "--bare", "-b", "main", origin)
	gitIn(t, filepath.Dir(origin), "clone", "-q", origin, x)

	author := append(proc.Unsigned(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	for _, args := range [][]string{{"commit", "-q", "--allow-empty", "-m", "base"}, {"push", "-q", "origin", "main"},
		{"remote", "set-head", "origin", "main"}} {
		if _, err := proc.GitEnv(ctx, x, author, args...); err != nil {
			t.Fatal(err)
		}
	}

	putSessions(t, a.Sessions, session.Session{Name: "chat-agent-coder", Kind: session.KindChat, State: session.StateRunning, StartedAt: 100})

	runs := &area.Runs{DB: a.DB, Now: time.Now}

	run, err := runs.Start(ctx, "coder", area.KindChat, "h", nil)
	if err != nil {
		t.Fatal(err)
	}

	dirs, err := a.Tasks.AddChatWorktrees(ctx, []string{"x"}, "c-1")
	if err != nil {
		t.Fatal(err)
	}

	if err = runs.SetSketch(ctx, run.ID, tasks.ChatTreesWords(dirs)); err != nil {
		t.Fatal(err)
	}

	return a, run
}

func TestChatDoneReposChat(t *testing.T) {
	t.Parallel()

	a, _ := reposChatApp(t)
	ctx := t.Context()
	runs := &area.Runs{DB: a.DB, Now: time.Now}

	s, err := a.Sessions.Get(ctx, "chat-agent-coder")
	if err != nil || s == nil {
		t.Fatalf("session: %v, %v", s, err)
	}

	wantReposRefusals(t, a, s)
	wantReportStored(t, runs, false)
	wantReposDone(t, a, s, "ABC-1", false)

	open, err := runs.Open(ctx)
	if err != nil || len(open) != 1 || open[0].Output.Report != "task ABC-1" {
		t.Errorf("the run's report: %+v, %v", open, err)
	}

	if _, err = os.Stat(filepath.Join(a.Paths.Repos, "x", ".claude", "worktrees", "ABC-1")); err != nil {
		t.Errorf("the worktree did not move to the task's branch: %v", err)
	}

	if _, err = (&ChatDone{Key: "ABC-2"}).handOver(&Ctx{Context: ctx, app: a}, a, s); err == nil {
		t.Error("a handed-over chat took another KEY")
	}

	writeTree(t, a.Paths.Work, map[string]string{"tasks/ABC-1/notes-origin.md": "origin"})
	wantReposDone(t, a, s, "ABC-1", true)
	wantCommitted(t, a, "tasks/ABC-1/notes-origin.md")
}

// wantReposRefusals expects the repos chat to refuse chat done without KEY or with -f, naming chat done KEY.
func wantReposRefusals(t *testing.T, a *app.App, s *session.Session) {
	t.Helper()

	result := filepath.Join(a.Paths.Work, "r.md")
	writeFiles(t, map[string]string{result: "Retry\n\nDone when:\n- x\n\nDid it.\nTwo."})

	for _, c := range []*ChatDone{{File: result}, {}, {Key: "ABC-1", File: result}} {
		_, err := c.handOver(&Ctx{Context: t.Context(), app: a}, a, s)
		wantUsage(t, "a repos chat without KEY or with -f", err)

		if err != nil && !strings.Contains(err.Error(), "chat done KEY") {
			t.Errorf("refusal %q does not name chat done KEY", err)
		}
	}
}

// wantReposDone runs chat done KEY in the repos chat and expects it to close the chat only when closes.
func wantReposDone(t *testing.T, a *app.App, s *session.Session, key string, closes bool) {
	t.Helper()

	closeChat, err := (&ChatDone{Key: TaskKey(key)}).handOver(&Ctx{Context: t.Context(), app: a}, a, s)
	if err != nil || (closeChat != nil) != closes {
		t.Errorf("chat done %s: closes %t, %v; want closes %t", key, closeChat != nil, err, closes)
	}
}

func TestCheckSketchResultWorktreeChat(t *testing.T) {
	t.Parallel()

	a := stewardApp(t, "")
	chat := &area.Run{ID: 4, Area: "coder", Kind: area.KindChat}

	if err := checkSketchResult(a, chat, "Just talked."); err != nil {
		t.Errorf("a plain coder chat refused a result: %v", err)
	}

	writeTree(t, a.Paths.Work, map[string]string{"issues/lanes/s4/.git": "gitdir: x\n"})

	for _, bad := range []string{"Just talked.", "Title\n\nNo section.\nTwo lines.", "\nDone when:\n- x"} {
		err := checkSketchResult(a, chat, bad)
		if err == nil || !strings.Contains(err.Error(), "worktree chat") {
			t.Errorf("a worktree chat took %q: %v", bad, err)
		}
	}

	if err := checkSketchResult(a, chat, "Retry on lock\n\nDone when:\n- it retries\n\nAdded a retry.\nTwo lines."); err != nil {
		t.Errorf("a worktree chat refused a full result: %v", err)
	}
}

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()

	for name, body := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
