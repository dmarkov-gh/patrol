package issueflow

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/bus"
	"patrol/internal/contract"
	"patrol/internal/engine"
	"patrol/internal/flowtest"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/proposal"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

func TestMockupStepAskLook(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	mockup := &tracker.Step{ID: 5, Item: 1, Step: tracker.StepMockup, Role: tracker.RoleDesigner}
	dir := r.runDir(mockup)

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, f := range []string{filepath.Join(dir, "a.png"), filepath.Join(dir, "notes.txt"), filepath.Join(root, "out.png")} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	stub(r).checkStepAsk = func(context.Context, int64, string, *tracker.StepAsk) error { return nil }

	ask := func(shots ...string) *tracker.End {
		return &tracker.End{Result: tracker.ResDone, Output: tracker.Output{StepAsks: []tracker.StepAsk{
			{Text: "does it read?", Bind: "before:code", Look: true, Shots: shots, URL: "http://localhost:5173/board"},
		}}}
	}

	end := ask(filepath.Join(dir, "a.png"))
	if err := r.checkStepAsks(t.Context(), mockup, end); err != nil {
		t.Fatalf("a shot of the run dir: %v", err)
	}

	if got := end.Output.StepAsks[0].Files; len(got) != 1 || got[0].Name != "a.png" || got[0].Kind != bus.UploadImage {
		t.Errorf("files %+v, want a.png as an image", got)
	}

	refusedShots(t, r, mockup, dir, root)
}

func refusedShots(t *testing.T, r *Runner, mockup *tracker.Step, dir, root string) {
	t.Helper()

	ask := func(shots ...string) *tracker.End {
		return &tracker.End{Result: tracker.ResDone, Output: tracker.Output{StepAsks: []tracker.StepAsk{
			{Text: "does it read?", Bind: "before:code", Look: true, Shots: shots, URL: "http://localhost:5173/board"},
		}}}
	}

	design := *mockup
	design.Step = tracker.StepDesign

	for name, c := range map[string]struct {
		st   *tracker.Step
		end  *tracker.End
		want bool
	}{
		"a shot outside the run dir": {mockup, ask(filepath.Join(root, "out.png")), false},
		"a shot that is no image":    {mockup, ask(filepath.Join(dir, "notes.txt")), false},
		"a plan step's shot":         {&tracker.Step{ID: 6, Item: 1, Step: tracker.StepPlan, Role: tracker.RoleArchitect}, ask(filepath.Join(dir, "a.png")), false},
		"a url alone":                {mockup, ask(), true},
		"a design step's url":        {&design, &tracker.End{Result: tracker.ResClean, Output: ask().Output}, true},
	} {
		if c.st.Step == tracker.StepPlan {
			c.end.Result = tracker.ResPlan
		}

		if err := r.checkStepAsks(t.Context(), c.st, c.end); (err == nil) != c.want {
			t.Errorf("%s: err %v, want ok %v", name, err, c.want)
		}
	}
}

func flagAfter(args []string, flag string) string {
	i := slices.Index(args, flag)
	if i < 0 || i+1 >= len(args) {
		return ""
	}

	return args[i+1]
}

func TestStepArgsCarryConfiguredModelAndEffort(t *testing.T) {
	t.Parallel()

	m := session.NewModels().WithRoles(flowtest.Roles())

	for _, role := range []string{tracker.RoleLead, tracker.RoleCoder} {
		args := engine.StepArgs(flowtest.Roles(), tracker.KindIssue, &tracker.Step{Role: role, Step: tracker.StepGroom}, "s.json", m.AgentProfile(role).Model, nil, nil)
		want := m.AgentProfile(role).Model

		if got := flagAfter(args, "--model"); got == "" || got != want.Model {
			t.Errorf("%s --model %q, want %q", role, got, want.Model)
		}

		if got := flagAfter(args, "--effort"); got == "" || got != want.Effort {
			t.Errorf("%s --effort %q, want %q", role, got, want.Effort)
		}
	}
}

func TestStepArgsModelOnTheStepWins(t *testing.T) {
	t.Parallel()

	args := engine.StepArgs(flowtest.Roles(), tracker.KindIssue, &tracker.Step{Role: tracker.RoleLead, Step: tracker.StepGroom, Model: "opus"}, "s.json",
		session.Model{Model: "sonnet", Effort: "high"}, nil, nil)

	if got := flagAfter(args, "--model"); got != "opus" {
		t.Fatalf("--model %q, want opus", got)
	}

	if got := flagAfter(args, "--effort"); got != "high" {
		t.Fatalf("--effort %q, want high", got)
	}

	args = engine.StepArgs(flowtest.Roles(), tracker.KindIssue, &tracker.Step{Role: tracker.RoleCoder, Step: tracker.StepCode, Model: "opus", Effort: "low"}, "s.json",
		session.Model{Model: "sonnet", Effort: "high"}, nil, nil)
	if got := flagAfter(args, "--effort"); got != "low" {
		t.Fatalf("--effort %q, want the step's low", got)
	}
}

func TestStepArgvMCP(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	put(t, filepath.Join(root, ".claude", "agents", "designer.md"), "---\nname: designer\ntools: Read, mcp__browser__*\n---\nbody\n")
	put(t, filepath.Join(root, ".claude", "agents", "lead.md"), "---\nname: lead\ntools: Read, Bash\n---\nbody\n")
	put(t, filepath.Join(root, ".mcp.json"), `{"mcpServers": {"docs": {"command": "docs-server"}, "jira": {"command": "jira-server"}}}`)

	models := session.NewModels().WithRoles(flowtest.Roles())
	lead := models.Agents["lead"]
	lead.MCP = []string{"docs"}
	models.Agents["lead"] = lead

	r := &Runner{Engine: engine.Build(&paths.Paths{Root: root}, nil, &fakeSessions{models: models}, &engine.Config{})}

	servers := func(role string) map[string]json.RawMessage {
		args, err := r.StepArgv(t.Context(), tracker.KindIssue, &tracker.Step{Item: 7, Role: role, ID: 3, Step: tracker.StepGroom}, "s.json")
		if err != nil || !slices.Contains(args, "--strict-mcp-config") {
			t.Fatalf("%s: %v, %v", role, args, err)
		}

		i := slices.Index(args, "--mcp-config")
		if i < 0 {
			return nil
		}

		var doc map[string]map[string]json.RawMessage
		if err = json.Unmarshal([]byte(args[i+1]), &doc); err != nil {
			t.Fatal(err)
		}

		return doc["mcpServers"]
	}

	designer := servers("designer")
	if len(designer) != 1 || !strings.Contains(string(designer["browser"]), "--session "+session.BrowserSession(SessionName(&tracker.Step{Item: 7, Role: "designer", ID: 3}))) {
		t.Errorf("designer servers %s", designer)
	}

	if got := servers("lead"); len(got) != 1 || got["docs"] == nil {
		t.Errorf("lead servers %s", got)
	}

	if got := servers("coder"); got != nil {
		t.Errorf("coder servers %s", got)
	}
}

func TestBrowserDirByStep(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	put(t, filepath.Join(root, ".claude", "agents", "designer.md"), "---\nname: designer\ntools: Read, mcp__browser__*\n---\nbody\n")

	p := &paths.Paths{Root: root, Work: filepath.Join(root, "_work")}
	r := &Runner{Engine: engine.Build(p, nil, &fakeSessions{models: session.NewModels().WithRoles(flowtest.Roles())}, &engine.Config{})}

	for _, step := range []string{tracker.StepMockup, tracker.StepDesign} {
		st := &tracker.Step{Item: 7, Role: "designer", ID: 3, Step: step, Attempt: 1, Round: 2}
		if got := r.BrowserDir(st); got == "" || got != r.runDir(st) {
			t.Errorf("%s dir %q, want %q", step, got, r.runDir(st))
		}
	}

	for _, step := range []string{tracker.StepReview, tracker.StepCode} {
		if got := r.BrowserDir(&tracker.Step{Item: 7, Step: step}); got != "" {
			t.Errorf("%s dir %q, want none", step, got)
		}
	}

	st := &tracker.Step{Item: 7, Role: "designer", ID: 3, Step: tracker.StepMockup, Attempt: 1, Round: 1}

	args, err := r.StepArgv(t.Context(), tracker.KindIssue, st, "s.json")
	if err != nil {
		t.Fatal(err)
	}

	if cfg := flagAfter(args, "--mcp-config"); !strings.Contains(cfg, r.runDir(st)) {
		t.Errorf("browser entry %s lacks %s", cfg, r.runDir(st))
	}
}

func TestStepDirsMakesRunDir(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	p := &paths.Paths{Root: root, Work: filepath.Join(root, "_work")}
	r := &Runner{Engine: engine.Build(p, nil, nil, &engine.Config{}), paths: p}

	mockup := &tracker.Step{ID: 5, Item: 7, Role: "designer", Step: tracker.StepMockup, Attempt: 1, Round: 1}
	if err := r.StepDirs(mockup); err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(root, "_work", "team", "designer", "runs", "step-5"); r.runDir(mockup) != want {
		t.Errorf("run dir %s, want %s", r.runDir(mockup), want)
	}

	for _, dir := range []string{r.runDir(mockup), r.ShotsDir(mockup)} {
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			t.Errorf("no dir %s: %v", dir, err)
		}
	}

	code := &tracker.Step{Item: 8, Step: tracker.StepCode, Attempt: 1, Round: 1}
	if err := r.StepDirs(code); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(r.ItemDir(8), "shots")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("code step made a shots dir: %v", err)
	}
}

// mockupStep is a started mockup step of a new issue, with its run dir made.
func mockupStep(t *testing.T, r *Runner) tracker.Step {
	t.Helper()

	id, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "mock"})
	noErr(t, err)
	noErr(t, r.t.PutGroom(t.Context(), id, tracker.RoleLead, groomed("a.go").Groom))
	noErr(t, r.t.SetState(t.Context(), id, tracker.RolePatrol, tracker.StateWorking, tracker.Waiting{}))

	st, err := r.t.StartStep(t.Context(), id, tracker.StepMockup, tracker.RoleDesigner, tracker.Tier{})
	noErr(t, err)
	noErr(t, r.StepDirs(&st))

	return st
}

func artifactPaths(t *testing.T, r *Runner, item int64) []string {
	t.Helper()

	arts, err := r.t.Artifacts(t.Context(), item)
	noErr(t, err)

	got := make([]string, 0, len(arts))
	for _, a := range arts {
		got = append(got, a.Path)
	}

	return got
}

func TestAddShotsCopiesFromRunDir(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	st := mockupStep(t, r)

	abs, rel := filepath.Join(r.runDir(&st), "a.png"), filepath.Join(r.runDir(&st), "sub", "b.png")
	put(t, abs, "A")
	put(t, rel, "B")

	noErr(t, r.addShots(t.Context(), &st, r.runDir(&st), []string{abs, "sub/b.png"}))

	got := artifactPaths(t, r, st.Item)
	want := []string{filepath.Join(r.ShotsDir(&st), "a.png"), filepath.Join(r.ShotsDir(&st), "b.png")}

	if !slices.Equal(got, want) {
		t.Fatalf("artifacts %v, want %v", got, want)
	}

	if fileText(t, want[0]) != "A" || fileText(t, want[1]) != "B" || fileText(t, abs) != "A" {
		t.Error("copies or the original differ")
	}

	arts, err := r.t.Artifacts(t.Context(), st.Item)
	noErr(t, err)

	if arts[0].Kind != tracker.ArtMockup || arts[0].Step != st.ID {
		t.Errorf("artifact %+v", arts[0])
	}

	other := filepath.Join(r.runDir(&st), "sub", "a.png")
	put(t, other, "C")
	noErr(t, r.addShots(t.Context(), &st, r.runDir(&st), []string{other}))

	if got = artifactPaths(t, r, st.Item); len(got) != 3 || got[2] != filepath.Join(r.ShotsDir(&st), "a-2.png") {
		t.Errorf("a name collision: %v", got)
	}
}

func TestPruneRunDir(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	st := mockupStep(t, r)
	run := r.runDir(&st)
	at := func(name string) string { return filepath.Join(run, name) }

	kept := []string{"finding.png", "dropped.png"}
	gone := []string{"shot.png", "sub/rel.png", "ask.png", "extra.png", "preview-diff.txt", "tmp/deep/x.png"}

	for _, name := range slices.Concat(kept, gone) {
		put(t, at(name), name)
	}

	outside := filepath.Join(t.TempDir(), "out.png")
	put(t, outside, "X")
	noErr(t, os.Symlink(outside, at("link.png")))
	noErr(t, os.Symlink(filepath.Dir(outside), at("linkdir")))

	copied := filepath.Join(r.ShotsDir(&st), "old.png")
	put(t, copied, "O")

	end := &tracker.End{Result: tracker.ResDone, Output: tracker.Output{
		Shots:    []string{at("shot.png"), "sub/rel.png", outside, ""},
		Findings: []contract.Finding{{Shot: at("finding.png")}},
		Dropped:  []contract.Finding{{Shot: "dropped.png"}},
		StepAsks: []tracker.StepAsk{{Shots: []string{"ask.png"}}},
	}}

	code := st
	code.Step = tracker.StepCode

	noErr(t, r.PruneRunDir(&code, end))
	noErr(t, r.PruneRunDir(&st, &tracker.End{Result: tracker.ResLost}))

	for _, name := range slices.Concat(kept, gone) {
		fileText(t, at(name))
	}

	noErr(t, r.PruneRunDir(&st, end))

	for _, name := range kept {
		fileText(t, at(name))
	}

	for _, name := range slices.Concat(gone, []string{"tmp", "link.png", "linkdir"}) {
		if _, err := os.Lstat(at(name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s stayed: %v", name, err)
		}
	}

	if fileText(t, outside) != "X" || fileText(t, copied) != "O" {
		t.Error("a file outside the run dir changed")
	}

	noErr(t, os.RemoveAll(run))
	noErr(t, r.PruneRunDir(&st, end))
}

func TestAddShotsRefusesOutsideRunDir(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	st := mockupStep(t, r)

	outside := filepath.Join(t.TempDir(), "out.png")
	put(t, outside, "X")
	noErr(t, os.Symlink(outside, filepath.Join(r.runDir(&st), "link.png")))
	noErr(t, os.Mkdir(filepath.Join(r.runDir(&st), "dir"), 0o755))

	noErr(t, r.addShots(t.Context(), &st, r.runDir(&st), []string{outside, filepath.Join(r.runDir(&st), "link.png"),
		filepath.Join(r.runDir(&st), "gone.png"), filepath.Join(r.runDir(&st), "dir"), "../../../x.png"}))

	if got := artifactPaths(t, r, st.Item); len(got) != 0 {
		t.Errorf("recorded %v", got)
	}

	if entries, err := os.ReadDir(r.ShotsDir(&st)); err != nil || len(entries) != 0 {
		t.Errorf("copied %v, %v", entries, err)
	}
}

func TestBriefListsCopiedMockup(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()
	st := mockupStep(t, r)

	put(t, filepath.Join(r.runDir(&st), "m.png"), "M")
	noErr(t, r.addShots(ctx, &st, r.runDir(&st), []string{"m.png"}))
	_, err := r.t.EndStep(ctx, st.ID, &tracker.End{Result: tracker.ResDone})
	noErr(t, err)

	ask, err := r.t.AskUser(ctx, &tracker.Ask{Item: st.Item, Step: st.ID, Question: "mockup?", Options: []tracker.Option{
		{Key: "A", Label: "approve", Action: tracker.ActApprove}}})
	noErr(t, err)
	_, err = r.t.Answer(ctx, ask, "A", "")
	noErr(t, err)

	dep, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "dependent"})
	noErr(t, err)

	g := groomed("b.go").Groom
	g.Deps = []int64{st.Item}
	noErr(t, r.t.PutGroom(ctx, dep, tracker.RoleLead, g))

	brief, err := r.t.Brief(ctx, dep, tracker.RoleCoder)
	noErr(t, err)

	mustContain(t, "brief", brief, filepath.Join(r.ShotsDir(&st), "m.png"))
}

func TestPlanNeedsAgentVerbs(t *testing.T) {
	t.Parallel()

	const prompt = ".claude/agents/designer.md"

	unlisted := contract.File{Path: "./" + prompt, Op: "change", Change: "name `scripts/patrol land now`"}
	verbs := contract.File{Path: "./app/features/issues/issues.go", Op: "change", Change: "grant the verb"}
	agents := contract.File{Path: "app/internal/agents/agents.yml", Op: "change", Change: "add the verb"}
	profiles := contract.File{Path: "app/internal/roles/profiles.go", Op: "change", Change: "add the verb"}
	featureTest := contract.File{Path: "./app/features/issues/issues_test.go", Op: "change", Change: "cover the verb"}

	for name, c := range map[string]struct {
		kind    tracker.Kind
		files   []contract.File
		refused bool
		noRule  bool
	}{
		"unlisted":          {tracker.KindIssue, []contract.File{unlisted}, true, false},
		"with the map":      {tracker.KindIssue, []contract.File{unlisted, verbs}, false, false},
		"agents only":       {tracker.KindIssue, []contract.File{unlisted, agents}, false, false},
		"profiles":          {tracker.KindIssue, []contract.File{unlisted, profiles}, false, false},
		"feature test only": {tracker.KindIssue, []contract.File{unlisted, featureTest}, true, false},
		"allowed":           {tracker.KindIssue, []contract.File{{Path: prompt, Op: "change", Change: "name `scripts/patrol preview diff`"}}, false, false},
		"no command":        {tracker.KindIssue, []contract.File{{Path: prompt, Op: "change", Change: "reword"}}, false, false},
		"part":              {tracker.KindPart, []contract.File{unlisted}, false, false},
		"no rule":           {tracker.KindIssue, []contract.File{{Path: prompt, Op: "change", Change: "reword"}}, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, _ := newRunner(t)
			ctx := t.Context()

			if c.noRule {
				r.unlistedCalls = nil
			}

			id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
			noErr(t, err)

			st := &tracker.Step{Item: id, Step: tracker.StepPlan, Role: tracker.RoleArchitect}
			end := &tracker.End{Result: tracker.ResPlan}
			end.Output.Plan = &tracker.Plan{Cause: "a.go:1", Files: slices.Clone(c.files), NoTests: "prose"}

			err = r.Apply(ctx, st, c.kind, end)

			var stored tracker.Plan

			lookup := r.t.LatestInto(ctx, id, tracker.DocPlan, &stored)

			if !c.refused {
				noErr(t, err)
				noErr(t, lookup)

				return
			}

			if !errors.Is(err, errUnlistedVerb) || lookup == nil {
				t.Fatalf("apply %v, lookup %v", err, lookup)
			}

			if c.noRule {
				return
			}

			mustContain(t, "refusal", err.Error(), prompt, "patrol land now", "designer step", featureFiles, agentsFile, profilesFile)
		})
	}
}

func TestPlanRefusesFolderRow(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	noErr(t, err)

	put(t, filepath.Join(r.Worktree(id), "app", "a.go"), "package app\n")

	apply := func(f contract.File) error {
		end := &tracker.End{Result: tracker.ResPlan}
		end.Output.Plan = &tracker.Plan{Cause: "a.go:1", Files: []contract.File{f}, NoTests: "prose"}

		return r.Apply(ctx, &tracker.Step{Item: id, Step: tracker.StepPlan, Role: tracker.RoleArchitect}, tracker.KindIssue, end)
	}

	for _, f := range []contract.File{
		{Path: "app", Op: contract.OpDelete, Change: "drop it"},
		{Path: "b.go", Op: contract.OpRename, To: "app", Change: "move it"},
	} {
		if err := apply(f); !errors.Is(err, contract.ErrPlan) || !strings.Contains(err.Error(), `"app"`) {
			t.Fatalf("%s %s: %v", f.Op, f.Path, err)
		}
	}

	for _, f := range []string{"app/a.go", "app/new.go"} {
		noErr(t, apply(contract.File{Path: f, Op: contract.OpChange, Change: "x"}))
	}
}

func TestCodeStepWithMarkersEndsBlocked(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	ctx := t.Context()
	id := conflictLane(t, r, root)

	checkConflict(t, r, root, id, r.refresh(ctx, id))

	st := &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder, Round: 1}

	prompt, err := r.prompt(ctx, st, &tracker.Item{ID: st.Item, Kind: tracker.KindIssue}, "")
	if err != nil || !strings.Contains(prompt, "hold conflict markers: docs/a.md.") {
		t.Fatalf("prompt %q %v", prompt, err)
	}

	if got := r.conflictPrompt(ctx, id); strings.Contains(got, "propose") {
		t.Fatalf("an unprotected conflict goes through propose: %q", got)
	}

	end := &tracker.End{Result: tracker.ResDone}
	if err = r.applyCode(ctx, id, end); err != nil || end.Result != tracker.ResBlocked {
		t.Fatalf("end %+v %v", end, err)
	}

	put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "both\n")

	end = &tracker.End{Result: tracker.ResDone}
	if err = r.applyCode(ctx, id, end); err != nil || end.Result != tracker.ResDone || len(r.conflicted(ctx, id)) != 0 {
		t.Fatalf("end %+v %v", end, err)
	}
}

func TestConflictInProtectedFileGoesThroughPropose(t *testing.T) {
	t.Parallel()

	const rel = ".claude/agents/x.md"

	r, _, root := newRunner(t)
	ctx := t.Context()

	commit := func(text string) {
		put(t, filepath.Join(root, rel), text)
		git(t, root, "add", "-f", rel)
		git(t, root, "commit", "-q", "-m", strings.TrimSpace(text))
	}

	commit("base\n")

	id := takeLane(t, r)
	file := filepath.Join(r.Worktree(id), rel)
	put(t, file, "lane\n")
	commit("main\n")

	if err := r.refresh(ctx, id); !errors.Is(err, ErrConflict) {
		t.Fatalf("refresh %v", err)
	}

	st := &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder, Round: 1}

	prompt, err := r.prompt(ctx, st, &tracker.Item{ID: id, Kind: tracker.KindIssue}, "")
	noErr(t, err)
	mustContain(t, "prompt", prompt, "does not apply to "+rel+":", "scripts/patrol propose PATH -f DRAFT -m WHY",
		"only after you answer done")

	_, err = store(t, r).Add(ctx, &proposal.Draft{Issue: id, Author: "item:1:coder:1", Target: proposal.Lane,
		Root: r.Worktree(id), Path: rel, Why: "merge", Data: []byte("both\n")})
	noErr(t, err)

	if got := fileText(t, file); !hasMarkers([]byte(got)) {
		t.Fatalf("the markers are gone before done: %q", got)
	}

	if end := applied(t, r, st); end.Result != tracker.ResDone || len(r.conflicted(ctx, id)) != 0 {
		t.Fatalf("end %+v", end)
	}

	if got := fileText(t, file); got != "both\n" {
		t.Fatalf("merged file %q", got)
	}
}

func TestConflictWithoutMarkersNeedsAChoice(t *testing.T) {
	t.Parallel()

	settle := map[string]func(t *testing.T, file string){
		"delete":  func(t *testing.T, file string) { t.Helper(); _ = os.Remove(file) },
		"rewrite": func(t *testing.T, file string) { t.Helper(); put(t, file, "merged\n") },
	}

	for name, choose := range settle {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			id := conflictLane(t, r, root)

			git(t, root, "rm", "-q", "docs/a.md")
			git(t, root, "commit", "-q", "-m", "drop a")

			if err := r.refresh(t.Context(), id); !errors.Is(err, ErrConflict) {
				t.Fatalf("refresh %v", err)
			}

			st := &tracker.Step{Item: id, Step: tracker.StepCode, Role: tracker.RoleCoder, Round: 1}

			if prompt := r.conflictPrompt(t.Context(), id); !strings.Contains(prompt, "without markers") ||
				!strings.Contains(prompt, "docs/a.md") || strings.Contains(prompt, "hold conflict markers") {
				t.Fatalf("prompt %q", prompt)
			}

			if end := applied(t, r, st); end.Result != tracker.ResBlocked || len(r.conflicted(t.Context(), id)) != 1 {
				t.Fatalf("an untouched file counted resolved: %+v", end)
			}

			choose(t, filepath.Join(r.Worktree(id), "docs", "a.md"))

			if end := applied(t, r, st); end.Result != tracker.ResDone || len(r.conflicted(t.Context(), id)) != 0 {
				t.Fatalf("end %+v", end)
			}
		})
	}
}

// blockedCode settles and stores a code step that answered blocked, ticks once and returns the lane's held reason.
func blockedCode(t *testing.T, r *Runner, id int64) string {
	t.Helper()

	ctx := t.Context()

	st, err := r.t.StartStep(ctx, id, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	end := &tracker.End{Result: tracker.ResBlocked, Output: tracker.Output{Report: "deadcode"}}
	noErr(t, r.applyCode(ctx, id, end))

	if end.Result != tracker.ResBlocked {
		t.Fatalf("end %+v", end)
	}

	_, err = r.t.EndStep(ctx, st.ID, end)
	noErr(t, err)

	ticks(t, r, 1)

	return r.Held()[id]
}

func TestBlockedCodeStagesAResolvedConflict(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	id := conflictLane(t, r, root)

	checkConflict(t, r, root, id, r.refresh(t.Context(), id))
	put(t, filepath.Join(r.Worktree(id), "docs", "a.md"), "both\n")

	held := blockedCode(t, r, id)

	if left := r.conflicted(t.Context(), id); len(left) != 0 {
		t.Fatalf("unmerged %q", left)
	}

	if !strings.Contains(held, "deadcode") || strings.Contains(held, "conflict left unresolved") {
		t.Fatalf("held %q", held)
	}
}

func TestBlockedCodeListsOnlyLeftFiles(t *testing.T) {
	t.Parallel()

	settle := map[string]func(t *testing.T, file string){
		"edit":   func(t *testing.T, file string) { t.Helper(); put(t, file, "both\n") },
		"delete": func(t *testing.T, file string) { t.Helper(); noErr(t, os.Remove(file)) },
	}

	for name, choose := range settle {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)
			moveMain(t, root, "docs/b.md", "base\n")
			id := takeLane(t, r)

			for _, f := range []string{"a.md", "b.md"} {
				put(t, filepath.Join(r.Worktree(id), "docs", f), "lane\n")
			}

			put(t, filepath.Join(root, "docs", "a.md"), "main\n")
			moveMain(t, root, "docs/b.md", "main\n")

			if err := r.refresh(t.Context(), id); !errors.Is(err, ErrConflict) {
				t.Fatalf("refresh %v", err)
			}

			choose(t, filepath.Join(r.Worktree(id), "docs", "b.md"))

			held := blockedCode(t, r, id)

			if left := r.conflicted(t.Context(), id); !slices.Equal(left, []string{"docs/a.md"}) {
				t.Fatalf("unmerged %q", left)
			}

			if !strings.Contains(held, "conflict left unresolved") || !strings.Contains(held, "docs/a.md") || strings.Contains(held, "b.md") {
				t.Fatalf("held %q", held)
			}
		})
	}
}

// applied ends the code step as done and returns what settling its lane made of it.
func applied(t *testing.T, r *Runner, st *tracker.Step) *tracker.End {
	t.Helper()

	end := &tracker.End{Result: tracker.ResDone}
	if err := r.applyCode(t.Context(), st.Item, end); err != nil {
		t.Fatal(err)
	}

	return end
}

var errRebase = errors.New("rebase failed")

func TestLeaveConflictWithoutUnmergedDropsTheRef(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "x"})
	if err != nil {
		t.Fatal(err)
	}

	if err = r.createWorktree(ctx, &tracker.Item{ID: id}); err != nil {
		t.Fatal(err)
	}

	wt := r.Worktree(id)
	put(t, filepath.Join(wt, "docs", "new.md"), "x\n")
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "lane")

	err = r.leaveConflict(ctx, wt, id, git(t, wt, "rev-parse", "HEAD"), mainBranch, errRebase)
	if _, typed := errors.AsType[*ConflictError](err); typed || !errors.Is(err, ErrConflict) {
		t.Fatalf("error %v", err)
	}

	if _, rerr := proc.Git(ctx, wt, "rev-parse", "--verify", "--quiet", conflictRef(id)); rerr == nil {
		t.Fatal("the conflict ref outlived a pick without conflicts")
	}
}

func TestStartedStepHasAModel(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	if err != nil {
		t.Fatal(err)
	}

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))

	ticks(t, r, 2)

	steps, err := r.t.Steps(ctx, id, 0)
	i := slices.IndexFunc(steps, func(s tracker.Step) bool { return s.Step == tracker.StepGroom })

	if err != nil || i < 0 {
		t.Fatalf("steps %v: %v", steps, err)
	}

	want := session.NewModels().WithRoles(flowtest.Roles()).AgentProfile(tracker.RoleLead).Model.Model
	if steps[i].Model != want {
		t.Fatalf("lead step model %q, want %q", steps[i].Model, want)
	}
}

// A review's answer is normalized: an unverified blocker becomes a should, a clean review is clean, a check left out
// is an error.
func TestSettleNormalizesReviews(t *testing.T) {
	t.Parallel()

	checks := contract.Checks(contract.ModeIssue)

	ok := make([]contract.OK, 0, len(checks))
	for _, c := range checks[1:] {
		ok = append(ok, contract.OK{Check: c, Read: "x"})
	}

	guess := contract.Finding{Check: checks[0], Severity: contract.SeverityBlocker, Text: "guess", Confidence: 90}
	faint := guess
	faint.Confidence = 50

	for _, c := range []struct {
		name     string
		step     string
		out      tracker.Output
		result   string
		severity contract.Severity
		dropped  int
		err      error
	}{
		{"unverified blocker", tracker.StepReview, tracker.Output{Findings: []contract.Finding{guess}, OK: ok}, tracker.ResFindings,
			contract.SeverityShould, 0, nil},
		{"low confidence", tracker.StepReview, tracker.Output{Findings: []contract.Finding{faint}, OK: ok}, tracker.ResClean, "", 1, nil},
		{"check left out", tracker.StepReview, tracker.Output{OK: ok}, contract.VerdictApprove, "", 0, contract.ErrReview},
		{"code step", tracker.StepCode, tracker.Output{}, contract.VerdictApprove, "", 0, nil},
	} {
		end := &tracker.End{Result: contract.VerdictApprove, Output: c.out}
		err := engine.Normalize(&tracker.Step{Step: c.step}, tracker.KindIssue, end, nil)

		var severity contract.Severity
		if len(end.Output.Findings) > 0 {
			severity = end.Output.Findings[0].Severity
		}

		if !errors.Is(err, c.err) || end.Result != c.result || severity != c.severity || len(end.Output.Dropped) != c.dropped {
			t.Errorf("%s: %v %s %+v", c.name, err, end.Result, end.Output)
		}
	}
}

// designIssue is a working issue with a design step open; mockup says it has a mockup round of its own.
func designIssue(t *testing.T, r *Runner, mockup bool) tracker.Step {
	t.Helper()

	ctx := t.Context()
	id := takeLane(t, r)

	if mockup {
		ms, err := r.t.StartStep(ctx, id, tracker.StepMockup, tracker.RoleDesigner, tracker.Tier{})
		noErr(t, err)
		_, err = r.t.AddArtifact(ctx, &tracker.Artifact{Item: id, Step: ms.ID, Kind: tracker.ArtMockup, Path: "mock.png"})
		noErr(t, err)
		_, err = r.t.EndStep(ctx, ms.ID, &tracker.End{Result: tracker.ResDone})
		noErr(t, err)
	}

	st, err := r.t.StartStep(ctx, id, tracker.StepDesign, tracker.RoleDesigner, tracker.Tier{})
	noErr(t, err)

	return st
}

func TestDesignStepWithoutMockupSettles(t *testing.T) {
	t.Parallel()

	noMockup := contract.OK{Check: contract.CheckMockup, Read: "x"}
	base := tracker.Output{}

	for _, c := range contract.Checks(contract.ModeDesign) {
		if c != contract.CheckMockup {
			base.OK = append(base.OK, contract.OK{Check: c, Read: "x"})
		}
	}

	withMockup := tracker.Output{OK: append([]contract.OK{noMockup}, base.OK...)}

	for name, c := range map[string]struct {
		mockup bool
		out    tracker.Output
		result string
	}{
		"no mockup":            {false, base, tracker.ResClean},
		"no mockup, ok on it":  {false, withMockup, tracker.ResClean},
		"mockup, ok left out":  {true, base, tracker.ResLost},
		"mockup, ok on mockup": {true, withMockup, tracker.ResClean},
	} {
		r, _, _ := newRunner(t)
		st := designIssue(t, r, c.mockup)

		noErr(t, os.MkdirAll(filepath.Dir(r.stepLog(&st)), 0o700))
		writeAnswer(t, r, &st, contract.VerdictApprove, &c.out)

		end := r.endOf(t.Context(), &st, tracker.KindIssue)
		if end.Result != c.result {
			t.Errorf("%s: ended %s, want %s: %+v", name, end.Result, c.result, end.Output)
		}

		if c.result == tracker.ResLost && !strings.Contains(end.Output.Report, "no finding or ok for mockup") {
			t.Errorf("%s: report %q", name, end.Output.Report)
		}
	}
}

func TestDesignCleanWithoutBrowserIsLost(t *testing.T) {
	t.Parallel()

	var out tracker.Output

	for _, c := range contract.Checks(contract.ModeDesign) {
		if c != contract.CheckMockup {
			out.OK = append(out.OK, contract.OK{Check: c, Read: "x"})
		}
	}

	browser := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"a","name":"mcp__browser__navigate"}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":"workspace gone","is_error":true}]}}
`

	should := out
	should.OK = out.OK[1:]
	should.Findings = []contract.Finding{{
		Check: out.OK[0].Check, Severity: contract.SeverityShould, Path: "ui/src/a.tsx", Text: "t", Fix: "f", Confidence: 90,
	}}

	for name, c := range map[string]struct {
		out    tracker.Output
		shot   bool
		result string
	}{
		"no shots":           {out, false, tracker.ResLost},
		"a should, no shots": {should, false, tracker.ResLost},
		"a shot":             {out, true, tracker.ResClean},
	} {
		r, _, _ := newRunner(t)
		st := designIssue(t, r, false)
		answered := c.out

		if c.shot {
			shot := filepath.Join(r.runDir(&st), "page.png")
			put(t, shot, "png")
			answered.Shots = []string{shot}
		}

		noErr(t, os.MkdirAll(filepath.Dir(r.stepLog(&st)), 0o700))
		writeAnswer(t, r, &st, contract.VerdictApprove, &answered)
		put(t, r.stepLog(&st), browser+fileText(t, r.stepLog(&st)))

		end := r.endOf(t.Context(), &st, tracker.KindIssue)
		if end.Result != c.result || c.result == tracker.ResLost && !strings.Contains(end.Output.Report, "workspace gone") {
			t.Errorf("%s: ended %s: %+v", name, end.Result, end.Output)
		}
	}
}

func TestBlindDesignStepEndsLost(t *testing.T) {
	t.Parallel()

	checks := contract.Checks(contract.ModeDesign)
	needWork := tracker.Output{Report: "half seen", StepAsks: []tracker.StepAsk{{Text: "look", Bind: tracker.BindAfterLand}}}
	needWork.Findings = []contract.Finding{{Check: checks[0], Severity: contract.SeverityBlocker, Path: "ui/src/a.tsx", Text: "t", Fix: "f"}}

	for _, c := range checks[1:] {
		needWork.OK = append(needWork.OK, contract.OK{Check: c, Read: "x"})
	}

	for name, c := range map[string]struct {
		mockup bool
		result string
		out    tracker.Output
	}{
		"design": {false, contract.VerdictNeedWork, needWork},
		"mockup": {true, tracker.ResDone, tracker.Output{Report: "drawn", StepAsks: needWork.StepAsks}},
	} {
		r, _, _ := newRunner(t)
		ctx := t.Context()

		var filed int

		stub(r).fileStepAsk = func(context.Context, int64, int64, *tracker.StepAsk) (int64, error) {
			filed++

			return int64(filed), nil
		}

		var st tracker.Step

		if c.mockup {
			var err error

			st, err = r.t.StartStep(ctx, takeLane(t, r), tracker.StepMockup, tracker.RoleDesigner, tracker.Tier{})
			noErr(t, err)
		} else {
			st = designIssue(t, r, true)
		}

		noErr(t, os.MkdirAll(filepath.Dir(r.stepLog(&st)), 0o700))
		writeAnswer(t, r, &st, c.result, &c.out)
		noErr(t, r.t.SetBlind(ctx, st.ID, true))

		end := r.endOf(ctx, &st, tracker.KindIssue)
		if end.Result != tracker.ResLost || filed != 0 || len(end.Output.Findings)+len(end.Output.StepAsks) != 0 ||
			!strings.Contains(end.Output.Report, "cmux was unavailable") || !strings.Contains(end.Output.Report, c.out.Report) {
			t.Errorf("%s marked: ended %s, %d asks filed: %+v", name, end.Result, filed, end.Output)
		}

		noErr(t, r.t.SetBlind(ctx, st.ID, false))

		if end = r.endOf(ctx, &st, tracker.KindIssue); end.Result == tracker.ResLost || filed != 1 {
			t.Errorf("%s unmarked: ended %s, %d asks filed: %+v", name, end.Result, filed, end.Output)
		}
	}
}

func TestDesignWaitsForCmux(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	id := uiIssue(t, r, f)

	var now atomic.Int64

	now.Store(time.Now().UnixNano())

	r.Clock = func() time.Time { return time.Unix(0, now.Load()) }

	back := filepath.Join(t.TempDir(), "back")
	ctx := testkit.FakeBin(hostCtx(t, r), t, "cmux",
		"#!/bin/sh\n[ -e '"+back+"' ] && { echo '[]'; exit 0; }\necho 'Error: Socket not found at /tmp/x/cmux.sock'\nexit 1\n")

	for _, wait := range []time.Duration{previewRetryFirst, 2 * previewRetryFirst} {
		ticksIn(ctx, t, r, 8)

		d := r.previewDelays[id]
		if slices.Contains(f.ran, "designer") || d.wait != wait {
			t.Fatalf("ran %v, pause %v; want no designer and %v", f.ran, d.wait, wait)
		}

		now.Add(int64(d.wait))
	}

	put(t, back, "")
	ticksIn(ctx, t, r, 8)

	if !slices.Contains(f.ran, "designer") {
		t.Fatalf("ran %v; want the designer once cmux answers", f.ran)
	}
}

func TestDesignPromptChecksLine(t *testing.T) {
	t.Parallel()

	for _, mockup := range []bool{false, true} {
		r, _, _ := newRunner(t)
		st := designIssue(t, r, mockup)

		var b strings.Builder

		got, err := r.promptTail(t.Context(), &b, &st, &tracker.Item{Kind: tracker.KindIssue}, "")
		noErr(t, err)

		line, _, _ := strings.Cut(strings.TrimPrefix(got, "Mode: design. Checks: "), "\n")
		if strings.Contains(line, contract.CheckMockup) != mockup {
			t.Errorf("mockup %v: checks line %q", mockup, line)
		}
	}
}

// sleepyClock is a clock whose wall and uptime a test moves apart, as a Mac's sleep does.
type sleepyClock struct{ now engine.ClockReading }

func (c *sleepyClock) read() engine.ClockReading { return c.now }

func (c *sleepyClock) sleep(d time.Duration) { c.now.Wall = c.now.Wall.Add(d) }

func (c *sleepyClock) run(d time.Duration) {
	c.sleep(d)
	c.now.Up += d
}

func (c *sleepyClock) drive(r *Runner) { r.ReadClock, r.LastRead = c.read, c.now }

// sleepyStep is a running step under an hour's step_timeout, on a clock the test moves.
func sleepyStep(t *testing.T) (r *Runner, f *fakeSessions, st tracker.Step, c *sleepyClock) {
	t.Helper()

	r, f, st = openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	stub(r).aliveFn = func(*session.Session) bool { return true }
	r.StepTimeout = time.Hour

	c = &sleepyClock{now: engine.ClockReading{Wall: time.Now()}}
	c.drive(r)

	return r, f, st, c
}

func TestStepTimeoutSkipsSleep(t *testing.T) {
	t.Parallel()

	r, f, st, c := sleepyStep(t)
	ctx := t.Context()

	c.sleep(2 * time.Hour)
	c.run(2 * time.Second)

	reads := 0
	r.ReadClock = func() engine.ClockReading {
		reads++

		if reads == 2 { // between settle's reading and the timeout check's
			c.sleep(2 * time.Hour)
			c.run(2 * time.Second)
		}

		return c.read()
	}

	r.settle(ctx, false)

	if got := onlyStep(t, r, st.Item); got.Result != "" || len(f.stops) != 0 || reads < 2 {
		t.Fatalf("step %+v, stops %v after %d readings, want it running", got, f.stops, reads)
	}

	again := restub(r, f, &Config{StepTimeout: time.Hour, Awake: r.Keeper}, nil)
	c.drive(again)
	again.settle(ctx, true)

	if got := onlyStep(t, r, st.Item); got.Result != "" || len(f.stops) != 0 {
		t.Fatalf("step %+v, stops %v after a patrol restart, want it running", got, f.stops)
	}

	c.run(time.Hour + time.Minute)
	again.settle(ctx, false)

	got := onlyStep(t, r, st.Item)
	if got.Result != tracker.ResStopped || !strings.HasPrefix(got.Output.Report, "timed out after ") {
		t.Errorf("step %+v, want it timed out after an hour awake", got)
	}
}

func TestCodeTimeoutContinuesOnceThenTellsSteward(t *testing.T) {
	t.Parallel()

	r, f, _ := newRunner(t)
	ctx := t.Context()
	tells := told(r)
	id := fileBug(t, r, "typo in docs")
	left := filepath.Join(r.Worktree(id), "docs", "a.md")

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	f.answers[tracker.RoleCoder] = func(string) (answer, func()) {
		return answer{}, func() {
			if !f.live {
				put(t, left, "half done\n")
			}

			f.live = true
		}
	}

	stub(r).aliveFn = func(*session.Session) bool { return true }

	ticks(t, r, 6)

	note := timeoutNote(t)

	prompts := func() []string { return f.prompts[tracker.RoleCoder] }
	if len(prompts()) != 1 || note == "" || strings.Contains(prompts()[0], note) {
		t.Fatalf("ran %v, want one code round without the note", f.ran)
	}

	timeOut := func(want string) {
		t.Helper()

		st := newestStepOf(t, r, id)
		r.StepTimeout = time.Nanosecond
		r.settle(ctx, false)
		r.StepTimeout = 0

		got := newestStepOf(t, r, id)
		if got.ID != st.ID || got.Result != want || !engine.TimedOut(&got) {
			t.Fatalf("step %+v, want it %s by the timeout", got, want)
		}

		ticks(t, r, 3)
	}

	first := newestStepOf(t, r, id)

	timeOut(tracker.ResLost)

	if len(prompts()) != 2 || !strings.Contains(prompts()[1], note) {
		t.Fatalf("ran %v, want a second code round told of the timeout", f.ran)
	}

	if next := newestStepOf(t, r, id); next.ID == first.ID || next.Attempt != first.Attempt {
		t.Errorf("step %+v after %+v, want a new one of the same attempt", next, first)
	}

	if data, err := os.ReadFile(left); err != nil || string(data) != "half done\n" {
		t.Errorf("worktree edit %q (%v), want it kept", data, err)
	}

	timeOut(tracker.ResStopped)

	if len(prompts()) != 2 || toldCount(tells, "code stopped") == 0 {
		t.Fatalf("ran %v, told %q, want no third round and the steward told", f.ran, *tells)
	}

	noErr(t, r.t.Retry(ctx, id, tracker.RoleSteward, tracker.StepCode, "go on", 0))
	ticks(t, r, 3)

	if len(prompts()) != 3 || !strings.Contains(prompts()[2], note) {
		t.Fatalf("ran %v, want the retried round told of the timeout", f.ran)
	}

	rerunNamesNewDeadline(t, r, id, prompts)

	other := []tracker.Step{{Step: tracker.StepCode, Ended: 1, Result: tracker.ResStopped,
		Output: tracker.Output{Report: "a new attempt began"}}}
	if got := timedOutPrompt(other, &tracker.Step{}, time.Hour); got != "" {
		t.Errorf("note after another stop: %q", got)
	}
}

// rerunNamesNewDeadline reruns the open code round from a copy with an old start, as after a long hold.
func rerunNamesNewDeadline(t *testing.T, r *Runner, id int64, prompts func() []string) {
	t.Helper()

	stale := newestStepOf(t, r, id)
	stale.Started = 0
	r.StepTimeout = time.Hour
	noErr(t, r.Rerun(t.Context(), &stale, "after a usage limit", r.settleHooks()))

	deadline := time.Unix(newestStepOf(t, r, id).Started, 0).Add(time.Hour).UTC().Format(time.RFC3339)
	if got := prompts()[len(prompts())-1]; !strings.Contains(got, deadline) {
		t.Errorf("rerun prompt %q, want the deadline %s of the new start", got, deadline)
	}
}

// timeoutNote is the note after a timeout without a limit, once the one with a limit is seen to add its deadline.
func timeoutNote(t *testing.T) string {
	t.Helper()

	const deadline = "2026-01-03T00:30:00Z"

	cut := []tracker.Step{{Step: tracker.StepCode, Ended: 1, Result: tracker.ResLost,
		Output: tracker.Output{Report: timeoutReport}}}
	started := &tracker.Step{Started: time.Date(2026, 1, 2, 23, 30, 0, 0, time.UTC).Unix()}
	note := timedOutPrompt(cut, started, 0)

	if got := timedOutPrompt(cut, started, time.Hour); !strings.HasPrefix(got, note) || !strings.Contains(got, deadline) ||
		strings.Contains(note, deadline) {
		t.Errorf("note with a limit %q, without %q, want only the first to name %s", got, note, deadline)
	}

	return note
}

func TestPartCodeTimeoutStops(t *testing.T) {
	t.Parallel()

	r, f, _ := devkubeRunner(t)
	part := devkubePart(t, r, "")

	st, err := r.t.StartStep(t.Context(), part.ID, tracker.StepCode, tracker.RoleCoder, tracker.Tier{})
	noErr(t, err)

	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())
	r.StepTimeout = time.Nanosecond

	settleNow(t.Context(), r, r.Timeout(t.Context(), &st, r.settleHooks()))

	if got := newestStepOf(t, r, part.ID); got.ID != st.ID || got.Result != tracker.ResStopped || !engine.TimedOut(&got) {
		t.Errorf("step %+v, want the part's code step stopped by the timeout", got)
	}
}

func TestStepSleepCreditSurvivesFailedWrite(t *testing.T) {
	t.Parallel()

	r, f, st, c := sleepyStep(t)
	ctx := t.Context()

	db, err := storetest.Open(t, r.paths)
	noErr(t, err)
	_, err = db.ExecContext(ctx, `CREATE TRIGGER no_slept BEFORE UPDATE OF slept ON item_step
		BEGIN SELECT RAISE(ABORT, 'no slept'); END`)
	noErr(t, err)

	c.sleep(2 * time.Hour)
	r.settle(ctx, false)

	if got := onlyStep(t, r, st.Item); got.Result != "" || got.Slept != 0 || len(f.stops) != 0 {
		t.Fatalf("step %+v, stops %v with the credit not stored, want it running", got, f.stops)
	}

	again := restub(r, f, &Config{StepTimeout: time.Hour, Awake: r.Keeper}, nil)
	c.drive(again)

	_, err = db.ExecContext(ctx, `DROP TRIGGER no_slept`)
	noErr(t, err)

	again.settle(ctx, false)
	first := onlyStep(t, again, st.Item).Slept
	again.settle(ctx, false)

	got := onlyStep(t, again, st.Item)
	if first <= 0 || first > int64((2*time.Hour)/time.Second) || got.Slept != first || got.Result != "" || len(f.stops) != 0 {
		t.Errorf("slept %d, then %+v, stops %v, want the sleep stored once and the step running", first, got, f.stops)
	}
}

// openGroom opens a lead step whose claude no process answers for.
func openGroom(t *testing.T) (r *Runner, f *fakeSessions, st tracker.Step) {
	t.Helper()

	r, f, _ = newRunner(t)
	ctx := t.Context()

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "typo in docs"})
	noErr(t, err)

	st, err = r.t.StartStep(ctx, id, tracker.StepGroom, tracker.RoleLead, tracker.Tier{})
	noErr(t, err)

	f.answers["lead"] = ans(tracker.ResGroomed, groomed("docs/a.md"))
	stub(r).aliveFn = func(*session.Session) bool { return false }

	return r, f, st
}

func stepRow(st *tracker.Step, state session.State, pid int, startedAt time.Time) map[string]*session.Session {
	name := SessionName(st)

	return map[string]*session.Session{name: {Name: name, State: state, PID: pid, StartedAt: startedAt.Unix()}}
}

func onlyStep(t *testing.T, r *Runner, id int64) tracker.Step {
	t.Helper()

	steps, err := r.t.AllSteps(t.Context(), id)
	if err != nil || len(steps) != 1 {
		t.Fatalf("steps %+v %v", steps, err)
	}

	return steps[0]
}

func TestSettleLeavesAStartingStep(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())

	r.settle(t.Context(), false)
	r.settle(t.Context(), true)

	if got := onlyStep(t, r, st.Item); got.Result != "" || got.Round != st.Round || len(f.ran) != 0 {
		t.Fatalf("a starting step was settled: %+v, ran %v", got, f.ran)
	}
}

func TestSettleEndsAStepWithItsLogAfterTheStartWindow(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now())

	r.settle(t.Context(), false)

	out, err := json.Marshal(answer{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")})
	noErr(t, err)

	line, err := json.Marshal(map[string]any{"type": "result", "result": "", "structured_output": json.RawMessage(out)})
	noErr(t, err)

	put(t, r.stepLog(&st), string(line)+"\n")

	f.rows = stepRow(&st, session.StateEnded, 0, time.Now())

	r.settle(t.Context(), false)

	if got := onlyStep(t, r, st.Item); got.Result != tracker.ResGroomed {
		t.Fatalf("step ended %q %q, want %q", got.Result, got.Output.Report, tracker.ResGroomed)
	}
}

func TestEndedStepLogDropsImages(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	image := strings.Repeat("A", 4096)

	out, err := json.Marshal(answer{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")})
	noErr(t, err)

	line, err := json.Marshal(map[string]any{"type": "result", "result": "", "structured_output": json.RawMessage(out),
		"usage": map[string]int{"input_tokens": 5, "output_tokens": 7}})
	noErr(t, err)

	put(t, r.stepLog(&st), `{"type":"system","subtype":"init","model":"m-1"}`+"\n"+
		`{"type":"user","source":{"type":"base64","data":"`+image+`"}}`+"\n"+string(line)+"\n")

	f.rows = stepRow(&st, session.StateEnded, 0, time.Now())

	r.settle(t.Context(), false)

	got := onlyStep(t, r, st.Item)
	if got.Result != tracker.ResGroomed || got.Tokens != 12 || got.Model != "m-1" {
		t.Fatalf("step %q, %d tokens, model %q", got.Result, got.Tokens, got.Model)
	}

	if strings.Contains(fileText(t, r.stepLog(&st)), image) {
		t.Error("the log keeps the image")
	}
}

func resultLog(t *testing.T, isError bool, a *answer) string {
	t.Helper()

	m := map[string]any{"type": "result", "result": "API Error: 403", "is_error": isError}

	if a != nil {
		out, err := json.Marshal(a)
		noErr(t, err)

		m["result"], m["structured_output"] = "", json.RawMessage(out)
	}

	line, err := json.Marshal(m)
	noErr(t, err)

	return string(line) + "\n"
}

// liveGroom opens a groom step whose claude runs and whose log holds text.
func liveGroom(t *testing.T, text string) (r *Runner, f *fakeSessions, st tracker.Step) {
	t.Helper()

	r, f, st = openGroom(t)
	stub(r).aliveFn = func(*session.Session) bool { return true }
	f.rows = stepRow(&st, session.StateRunning, os.Getpid(), time.Now().Add(-2*session.StartGrace))

	put(t, r.stepLog(&st), text)

	return r, f, st
}

func TestSettleEndsALiveStepOnItsAnswer(t *testing.T) {
	t.Parallel()

	good := &answer{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")}
	r, f, st := liveGroom(t, resultLog(t, false, good))

	r.settle(t.Context(), false)

	if got := onlyStep(t, r, st.Item); got.Result != tracker.ResGroomed || len(f.stops) != 1 {
		t.Fatalf("step %q %q, stops %v, want groomed and one stop", got.Result, got.Output.Report, f.stops)
	}
}

func TestSettleKeepsALiveStepOnAnErrorResult(t *testing.T) {
	t.Parallel()

	r, f, st := liveGroom(t, resultLog(t, true, nil))

	r.settle(t.Context(), false)

	if got := onlyStep(t, r, st.Item); got.Result != "" || len(f.stops) != 0 {
		t.Fatalf("step %q, stops %v, want open and none", got.Result, f.stops)
	}
}

func TestSettleEndsALiveStepOnTheAnswerAfterAnErrorResult(t *testing.T) {
	t.Parallel()

	good := &answer{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")}
	r, f, st := liveGroom(t, resultLog(t, true, nil)+resultLog(t, false, good))

	r.settle(t.Context(), false)

	if got := onlyStep(t, r, st.Item); got.Result != tracker.ResGroomed || len(f.stops) != 1 {
		t.Fatalf("step %q %q, stops %v, want groomed and one stop", got.Result, got.Output.Report, f.stops)
	}
}

func trimFixture(t *testing.T, r *Runner, id int64, lines ...string) (path, text string) {
	t.Helper()

	path = filepath.Join(r.ItemDir(id), "steps", "0-groom-1.jsonl")
	text = strings.Join(lines, "\n") + "\n"
	put(t, path, text)

	return path, text
}

func fileText(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	noErr(t, err)

	return string(data)
}

func TestTrimLogs(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	ctx := t.Context()

	out, err := json.Marshal(answer{Result: tracker.ResGroomed, Output: *groomed("docs/a.md")})
	noErr(t, err)

	result, err := json.Marshal(map[string]any{"type": "result", "result": "", "structured_output": json.RawMessage(out)})
	noErr(t, err)

	const (
		initJSON = `{"type":"system","subtype":"init","model":"opus"}`
		chatter  = `{"type":"assistant","message":"a screenshot"}`
	)

	closed := wontfixIssue(t, r)
	oldPath, _ := trimFixture(t, r, closed, initJSON, chatter, string(result), chatter)
	noResult := wontfixIssue(t, r)
	emptyPath, _ := trimFixture(t, r, noResult, initJSON, chatter)

	open, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "open"})
	noErr(t, err)

	openPath, openText := trimFixture(t, r, open, initJSON, chatter, string(result), chatter)

	running, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "running"})
	noErr(t, err)

	_, err = r.t.StartStep(ctx, running, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
	noErr(t, err)
	noErr(t, r.t.SetState(ctx, running, tracker.RoleSteward, tracker.StateWontfix, tracker.Waiting{}))

	runningPath, runningText := trimFixture(t, r, running, initJSON, chatter, string(result), chatter)
	before := map[string]string{oldPath: fileText(t, oldPath), emptyPath: fileText(t, emptyPath), openPath: openText,
		runningPath: runningText}
	after := map[string]string{oldPath: string(result) + "\n", emptyPath: "", openPath: openText, runningPath: runningText}

	gone := checkFiles(t, oldPath)
	flaky := filepath.Join(filepath.Dir(oldPath), "flaky-1.log")
	put(t, flaky, "flaky")
	before[flaky], after[flaky] = "flaky", "flaky"

	for _, path := range checkFiles(t, openPath) {
		before[path], after[path] = "saved", "saved"
	}

	// Closed after the cutoff: nothing is cut.
	trimmed(t, r, time.Now().Add(-time.Hour).Unix(), 0, before)

	cutoff := time.Now().Add(time.Hour).Unix()
	trimmed(t, r, cutoff, 2+len(gone), after)

	for _, path := range gone {
		if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is not removed: %v", path, err)
		}
	}

	if res, ok := engine.ReadLog(oldPath); !ok || res.Answer == nil || res.Answer.Result != tracker.ResGroomed {
		t.Fatalf("readLog of the trimmed log: %+v %v", res, ok)
	}

	trimmed(t, r, cutoff, 0, after)
}

type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n

	return n, err
}

func TestLogTrimmed(t *testing.T) {
	t.Parallel()

	result := `{"type":"result","result":"ok"}`
	chatter := strings.Repeat("x", 1<<20)

	tests := []struct {
		name    string
		data    string
		trimmed bool
		maxRead int
	}{
		{"empty", "", true, 0},
		{"result line", result + "\n", true, 0},
		{"result line without newline", result, false, 0},
		{"non-result line", `{"type":"assistant"}` + "\n", false, 0},
		{"result line then chatter", result + "\n" + chatter, false, len(result) + 1 + 4096},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			cr := &countingReader{r: strings.NewReader(tt.data)}

			got, err := logTrimmed(cr)
			if err != nil || got != tt.trimmed {
				t.Fatalf("logTrimmed = %v, %v; want %v", got, err, tt.trimmed)
			}

			if tt.maxRead > 0 && cr.n > tt.maxRead {
				t.Fatalf("read %d bytes, want at most %d", cr.n, tt.maxRead)
			}
		})
	}
}

func TestTrimLogVanished(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "gone", "steps", "1-review-1.jsonl")

	if did, err := trimLog(path); did || err != nil {
		t.Fatalf("trimLog = %v, %v, want false, nil", did, err)
	}

	if _, err := os.Stat(path + ".trim"); err == nil {
		t.Fatal("a .trim file was left")
	}
}

func TestTrimLogsSkipsPrunedItem(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	line := `{"type":"result","result":"x"}`
	chatter := `{"type":"assistant","message":"a"}`

	gone := wontfixIssue(t, r)
	gonePath, _ := trimFixture(t, r, gone, chatter, line, chatter)
	noErr(t, os.RemoveAll(filepath.Dir(gonePath)))

	kept := wontfixIssue(t, r)
	keptPath, _ := trimFixture(t, r, kept, chatter, line, chatter)

	trimmed(t, r, time.Now().Add(time.Hour).Unix(), 1, map[string]string{keptPath: line + "\n"})
}

func TestUnreadableLogIsAnError(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	line := `{"type":"result","result":"x"}`
	chatter := `{"type":"assistant","message":"a"}`

	bad := wontfixIssue(t, r)
	badPath, _ := trimFixture(t, r, bad, chatter, line, chatter)
	good := wontfixIssue(t, r)
	goodPath, _ := trimFixture(t, r, good, chatter, line, chatter)

	noErr(t, os.Chmod(badPath, 0))
	t.Cleanup(func() { _ = os.Chmod(badPath, 0o600) })

	cutoff := time.Now().Add(time.Hour).Unix()

	got, err := r.UntrimmedLogs(t.Context(), cutoff)
	if err == nil || !slices.Equal(got, []string{goodPath}) {
		t.Fatalf("listed %v %v, want %s and an error for the log nobody can read", got, err, goodPath)
	}

	if n, terr := r.TrimLogs(t.Context(), cutoff); terr == nil || n != 1 || fileText(t, goodPath) != line+"\n" {
		t.Fatalf("cut %d %v, want the readable log cut and an error for the other", n, terr)
	}
}

func TestUntrimmedLogs(t *testing.T) {
	t.Parallel()

	r, _, _ := newRunner(t)
	line := `{"type":"result","result":"x"}`
	chatter := `{"type":"assistant","message":"a"}`

	long := wontfixIssue(t, r)
	longPath, _ := trimFixture(t, r, long, chatter, line, chatter)
	short := wontfixIssue(t, r)
	shortPath, _ := trimFixture(t, r, short, line)

	running, err := r.t.File(t.Context(), &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginUser, Title: "running"})
	noErr(t, err)
	_, err = r.t.StartStep(t.Context(), running, tracker.StepTriage, tracker.RoleSteward, tracker.Tier{})
	noErr(t, err)
	noErr(t, r.t.SetState(t.Context(), running, tracker.RoleSteward, tracker.StateWontfix, tracker.Waiting{}))

	runningPath, _ := trimFixture(t, r, running, chatter, line, chatter)
	_ = checkFiles(t, runningPath)
	want := append([]string{longPath}, checkFiles(t, longPath)...)
	slices.Sort(want)

	cutoff := time.Now().Add(time.Hour).Unix()

	got, err := r.UntrimmedLogs(t.Context(), cutoff)
	slices.Sort(got)

	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("listed %v %v, want %v (not %s, trimmed, nor the files of an item with a running step)", got, err, want, shortPath)
	}

	if got, err = r.UntrimmedLogs(t.Context(), time.Now().Add(-time.Hour).Unix()); err != nil || len(got) != 0 {
		t.Fatalf("listed %v %v before the items closed, want none", got, err)
	}

	if text := fileText(t, longPath); !strings.Contains(text, "assistant") {
		t.Fatalf("listing cut the log: %q", text)
	}
}

// checkFiles writes saved check output beside the step log at logPath.
func checkFiles(t *testing.T, logPath string) []string {
	t.Helper()

	names := []string{"checks-1.log", "checks-1.json", "checks-idle-1.log", "checks-idle-1.test.json"}
	written := make([]string, 0, len(names))

	for _, name := range names {
		path := filepath.Join(filepath.Dir(logPath), name)
		put(t, path, "saved")

		written = append(written, path)
	}

	return written
}

// trimmed runs TrimLogs and checks how many files it cut and what each log holds after.
func trimmed(t *testing.T, r *Runner, cutoff int64, want int, texts map[string]string) {
	t.Helper()

	if n, err := r.TrimLogs(t.Context(), cutoff); n != want || err != nil {
		t.Fatalf("cut %d, %v, want %d", n, err, want)
	}

	for path, text := range texts {
		if got := fileText(t, path); got != text {
			t.Errorf("%s holds %q, want %q", path, got, text)
		}
	}
}

func TestSettleFinishesAStaleSession(t *testing.T) {
	t.Parallel()

	old := time.Now().Add(-2 * session.StartGrace)

	for _, c := range []struct {
		name string
		row  func(st *tracker.Step) map[string]*session.Session
	}{
		{"past the grace", func(st *tracker.Step) map[string]*session.Session {
			return stepRow(st, session.StateRunning, os.Getpid(), old)
		}},
		{"ended", func(st *tracker.Step) map[string]*session.Session {
			return stepRow(st, session.StateEnded, 0, time.Now())
		}},
	} {
		r, f, st := openGroom(t)
		f.rows = c.row(&st)

		r.settle(t.Context(), false)

		if got := onlyStep(t, r, st.Item); got.Result != tracker.ResLost {
			t.Errorf("%s: settle(false) left %q, want lost", c.name, got.Result)
		}

		r, f, st = openGroom(t)
		f.rows = c.row(&st)

		r.settle(t.Context(), true)

		if len(f.ran) != 1 {
			t.Errorf("%s: settle(true) ran %v, want a rerun", c.name, f.ran)
		}
	}
}

func TestReadLogLimitRejected(t *testing.T) {
	t.Parallel()

	res, ok := engine.ReadLog(filepath.Join("testdata", "limit-rejected.jsonl"))
	if !ok || res.Answer != nil || res.Tokens != 0 {
		t.Fatalf("readLog = %+v, %v, want a result with no answer and no tokens", res, ok)
	}

	l := res.Limits
	if !l.Rejected || l.Until != 1794323400 || len(l.Windows) != 2 {
		t.Fatalf("limits = %+v, want rejected until 1794323400 with two windows", l)
	}

	if w := l.Windows[0]; w.Name != "five_hour" || w.Percent != 100 || w.Status != "rejected" {
		t.Errorf("first window = %+v, want five_hour 100 rejected", w)
	}

	if w := l.Windows[1]; w.Name != "seven_day" || w.Percent != 53 || w.ResetsAt != 1794351600 {
		t.Errorf("second window = %+v, want seven_day 53 resetting at 1794351600", w)
	}
}

// limitedLog is a step log ending in a usage-limit rejection that lifts at reset (unix seconds).
func limitedLog(reset string) string {
	return `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":` + reset +
		`,"unifiedWindows":{"five_hour":{"utilization":1,"resetsAt":` + reset + `,"status":"rejected"}}}}` + "\n" +
		`{"type":"result","subtype":"success","is_error":true,"terminal_reason":"api_error","api_error":"usage_limit_reached",` +
		`"usage":{"input_tokens":0,"output_tokens":0}}` + "\n"
}

// apiErrorLog is a step log ending in the 403 an outage of the API returned.
const apiErrorLog = `{"type":"result","subtype":"success","is_error":true,"terminal_reason":"api_error","api_error_status":403,` +
	`"result":"Failed to authenticate. API Error: 403 Attention Required! | Cloudflare","usage":{"input_tokens":0,"output_tokens":0}}` + "\n"

// ageLog sets a log's mtime back by d.
func ageLog(t *testing.T, path string, d time.Duration) {
	t.Helper()

	old := time.Now().Add(-d)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestAPIErrorStepRerunsOnceAfterGrace(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	ctx := t.Context()

	put(t, r.stepLog(&st), apiErrorLog)

	r.settle(ctx, false)
	wantSteps(t, r, st.Item, 0, "")

	if len(f.ran) != 0 {
		t.Fatalf("ran %v: a step with an API error waits out the grace first", f.ran)
	}

	ageLog(t, r.stepLog(&st), limitGrace+time.Minute)

	r.settle(ctx, false)
	wantSteps(t, r, st.Item, 0, "")

	if len(f.ran) != 1 || f.ran[0] != tracker.RoleLead {
		t.Fatalf("ran %v, want the step rerun once after the grace", f.ran)
	}

	if retried, err := r.t.APIRetried(ctx, st.ID); err != nil || !retried {
		t.Errorf("the rerun left the API retry unset: %t, %v", retried, err)
	}
}

func TestAPIErrorStepEndsLostTheSecondTime(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)

	put(t, r.stepLog(&st), apiErrorLog)
	ageLog(t, r.stepLog(&st), limitGrace+time.Minute)

	noErr(t, r.t.MarkAPIRetried(t.Context(), st.ID))

	r.settle(t.Context(), false)

	got := onlyStep(t, r, st.Item)
	if got.Result != tracker.ResLost || len(f.ran) != 0 {
		t.Fatalf("step %q, ran %v, want lost with no rerun", got.Result, f.ran)
	}

	for _, want := range []string{"api error 403", "Failed to authenticate"} {
		if !strings.Contains(got.Output.Report, want) {
			t.Errorf("report %q lacks %q", got.Output.Report, want)
		}
	}
}

func TestUsageLimitIsNotAnAPIErrorHold(t *testing.T) {
	t.Parallel()

	r, _, st := openGroom(t)
	ctx := t.Context()

	put(t, r.stepLog(&st), limitedLog(strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))

	if again, hold := r.HeldByAPIError(ctx, &st); again || hold {
		t.Errorf("heldByAPIError = %v, %v for a usage limit, want false, false", again, hold)
	}

	if _, hold := r.HeldByLimit(ctx, &st); !hold {
		t.Error("heldByLimit does not hold a usage limit")
	}
}

func TestEndDeadHoldsLimitedStep(t *testing.T) {
	t.Parallel()

	r, f, st := openGroom(t)
	ctx := t.Context()

	reset := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	put(t, r.stepLog(&st), limitedLog(reset))

	live := true
	stub(r).liveFn = func(tracker.Kind) bool { return live }

	r.settle(ctx, false)
	wantSteps(t, r, st.Item, 0, "")

	if len(f.ran) != 0 {
		t.Fatalf("ran %v: a step held by a limit before its reset time starts nothing", f.ran)
	}

	put(t, r.stepLog(&st), limitedLog("1794323400"))

	live = false

	r.settle(ctx, false)
	wantSteps(t, r, st.Item, 0, "")

	live = true

	r.settle(ctx, false)

	if len(f.ran) != 1 || f.ran[0] != tracker.RoleLead {
		t.Fatalf("ran %v, want the held step rerun once the limit lifted and its kind is live", f.ran)
	}

	r.settle(ctx, false)
	wantSteps(t, r, st.Item, st.Round, tracker.ResGroomed)
}
