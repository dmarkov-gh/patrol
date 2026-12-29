// Package rightpins pins who holds the rights of patrol, over every non-test Go file of app/.
package rightpins

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"patrol/internal/repotest"
)

func noErrT(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}

// uses are how often each non-test Go file uses a thing, by the thing.
type uses map[string]map[string]int

func (u uses) add(what, file string) {
	if u[what] == nil {
		u[what] = map[string]int{}
	}

	u[what][file]++
}

// rightNames are counted wherever they are used, rightCalls where called as a method, rightFields where written,
// rightWords in a string.
func rightNames() []string {
	return []string{"SetDeputyLevel", "DeputyPass", "TakeAsk", "AnswerDeputy",
		"AnswerPicked", "AnswerTree", "AnswerItemAsk", "AnswerAskWord", "tapAsk", "answerApproval", "approvedOf",
		"withCommandID", "commandIDKey", "stepSettings", "StepArgs", "StepArgv", "pullArgv", "LaunchMCP", "LaunchSpec", "ExecTo", "detach",
		"startLongBuild", "OpenVerdicts", "EndVerdict", "FreeVerdict", "NoteDeputyAnswer", "runJudge", "judgeArgs", "JudgeSettings",
		"OutputDeputyRechecked", "deputyRecheck", "fileRechecked", "AnswerRecheck"}
}

// rightLiterals are the types counted where a value of them is made: Launch is what the session store starts in a
// terminal and what the engine starts a step with. Of the types named Verdict only the deputy's counts.
func rightLiterals() []string {
	return []string{"Launch", "runnerSteps", "partWorker", "ReplyRow", "deputy.Verdict"}
}

func rightCalls() []string { return []string{"Answer", "LaunchStep", "Detached", "Exec", "Apply"} }

func rightFields() []string {
	return []string{"Approved", "Carried", "DeputyVoid", "GateReplay", "LandCover", "LandStands", "LaneHeld", "UnlistedCalls",
		"laneHeld", "unlistedCalls"}
}

func rightWords() []string { return []string{"PATROL_SESSION", "deputy_"} }

// rightImports are the names of other packages counted by their import path; a read of the environment's session is none.
func rightImports() []string {
	return []string{"patrol/internal/claude.Launch", "patrol/internal/issueflow.Build", "patrol/internal/session.Env"}
}

func rightUses(fsys fs.FS) (uses, error) {
	out := uses{}

	err := fs.WalkDir(fsys, ".", func(rel string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return err
		}

		src, err := fs.ReadFile(fsys, rel)
		if err != nil {
			return err
		}

		file, err := parser.ParseFile(token.NewFileSet(), rel, src, parser.SkipObjectResolution)
		if err != nil {
			return err
		}

		out.read(rel, file)

		return nil
	})

	return out, err
}

// read adds the uses in file, whose declarations of a counted name are none.
func (u uses) read(rel string, file *ast.File) {
	imports, declared, envRead := importsOf(file), map[*ast.Ident]bool{}, map[ast.Expr]bool{}

	ast.Inspect(file, func(n ast.Node) bool {
		for _, name := range declaredBy(n) {
			declared[name] = true
		}

		switch n := n.(type) {
		case *ast.Ident:
			if !declared[n] && slices.Contains(rightNames(), n.Name) {
				u.add(n.Name, rel)
			}
		case *ast.SelectorExpr:
			full := importOf(n.X, imports)
			if slices.Contains(rightImports(), full+"."+n.Sel.Name) && !envRead[n] {
				u.add(path.Base(full)+"."+n.Sel.Name, rel)
			}
		case *ast.CompositeLit:
			u.literal(rel, file.Name.Name, n.Type, imports)
		case *ast.CallExpr:
			sel, ok := n.Fun.(*ast.SelectorExpr)

			switch {
			case !ok:
			case importOf(sel.X, imports) == "os" && slices.Contains([]string{"Getenv", "LookupEnv"}, sel.Sel.Name):
				envRead[n.Args[0]] = true
			case importOf(sel.X, imports) == "" && slices.Contains(rightCalls(), sel.Sel.Name):
				u.add(sel.Sel.Name+"()", rel)
			}
		case *ast.AssignStmt:
			for _, l := range n.Lhs {
				u.field(rel, l, false)
			}
		case *ast.KeyValueExpr:
			u.field(rel, n.Key, true)
		case *ast.BasicLit:
			u.words(rel, n)
		}

		return true
	})
}

// declaredBy are the names of the function, type, field or parameters n declares.
func declaredBy(n ast.Node) []*ast.Ident {
	switch n := n.(type) {
	case *ast.FuncDecl:
		return []*ast.Ident{n.Name}
	case *ast.TypeSpec:
		return []*ast.Ident{n.Name}
	case *ast.Field:
		return n.Names
	}

	return nil
}

// field adds a write of a counted field: x is the assigned expression, or the key of a literal.
func (u uses) field(rel string, x ast.Expr, key bool) {
	name, ok := x.(*ast.Ident)
	ok = ok && key

	if sel, sok := x.(*ast.SelectorExpr); sok && !key {
		name, ok = sel.Sel, true
	}

	if ok && slices.Contains(rightFields(), name.Name) {
		u.add(name.Name+" =", rel)
	}
}

// words adds the counted words a string holds.
func (u uses) words(rel string, lit *ast.BasicLit) {
	for _, w := range rightWords() {
		if lit.Kind == token.STRING && strings.Contains(lit.Value, w) {
			u.add(strconv.Quote(w), rel)
		}
	}
}

// literal adds a literal of a counted type but the launch package's record of a launch.
func (u uses) literal(rel, pkg string, typ ast.Expr, imports map[string]string) {
	name, ok := typ.(*ast.Ident)

	if sel, sok := typ.(*ast.SelectorExpr); sok {
		name, pkg, ok = sel.Sel, path.Base(importOf(sel.X, imports)), true
	}

	if !ok || pkg == "launch" {
		return
	}

	for _, counted := range []string{name.Name, pkg + "." + name.Name} {
		if slices.Contains(rightLiterals(), counted) {
			u.add(counted+"{", rel)
		}
	}
}

// importOf is the import path x names, "" for a value.
func importOf(x ast.Expr, imports map[string]string) string {
	if name, ok := x.(*ast.Ident); ok {
		return imports[name.Name]
	}

	return ""
}

func importsOf(file *ast.File) map[string]string {
	imports := map[string]string{}

	for _, spec := range file.Imports {
		full, _ := strconv.Unquote(spec.Path.Value)

		name := path.Base(full)
		if spec.Name != nil {
			name = spec.Name.Name
		}

		imports[name] = full
	}

	return imports
}

// drift are the uses got has more or fewer of than want.
func (u uses) drift(want uses) []string {
	var out []string

	for _, what := range slices.Sorted(maps.Keys(merged(u, want))) {
		for _, file := range slices.Sorted(maps.Keys(merged(u[what], want[what]))) {
			if got, n := u[what][file], want[what][file]; got != n {
				out = append(out, fmt.Sprintf("%s: %s %d times, want %d", what, file, got, n))
			}
		}
	}

	return out
}

func merged[V any](a, b map[string]V) map[string]bool {
	out := map[string]bool{}

	for _, m := range []map[string]V{a, b} {
		for k := range m {
			out[k] = true
		}
	}

	return out
}

// TestRightsHaveOneSource pins who may answer an ask, set the deputy's level, tell the user from a session and build a
// launch: a new place is the user's to approve, as this file is.
func TestRightsHaveOneSource(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	got, err := rightUses(os.DirFS("../.."))
	noErrT(t, err)

	if d := got.drift(pinnedUses()); len(d) > 0 {
		t.Errorf("rights drift:\n%s", strings.Join(d, "\n"))
	}
}

func pinnedUses() uses {
	return uses{
		// The deputy's level.
		`"deputy_"`: {"features/issues/issues.go": 7, "internal/area/run.go": 1, "internal/dashboard/records.go": 9,
			"internal/deputy/migration.go": 1, "internal/deputy/recheck.go": 1, "internal/features/grants.go": 1,
			"internal/patrol/patrol.go": 1, "internal/tracker/deputy.go": 11, "internal/tracker/deputy_page.go": 5,
			"internal/tracker/deputy_recheck.go": 11, "internal/tracker/deputy_summary.go": 10, "internal/tracker/listed.go": 3,
			"internal/tracker/shape.go": 2},
		"SetDeputyLevel": {"features/issues/issues.go": 1, "internal/patrol/host.go": 1},
		// Who keeps an ask from the deputy.
		"TakeAsk": {"features/issues/issues.go": 1, "internal/patrol/host.go": 1},
		// The deputy's pass.
		"DeputyPass":    {"features/issues/issues.go": 1, "internal/patrol/host.go": 1},
		"withCommandID": {"internal/patrol/patrol.go": 1},
		"commandIDKey":  {"internal/patrol/answers.go": 2},
		// Who has guard recheck the deputy's answers and stores what it says.
		"OutputDeputyRechecked": {"features/issues/issues.go": 1, "internal/area/agent.go": 1, "internal/features/grants.go": 2,
			"internal/patrol/deputy_recheck.go": 1, "sdk/sdk.go": 2},
		"deputyRecheck": {"internal/patrol/host.go": 1},
		"fileRechecked": {"internal/patrol/act.go": 1},
		"AnswerRecheck": {"internal/patrol/deputy_recheck.go": 1},
		// Who writes an approver's verdict and starts its run.
		"OpenVerdicts":     {"internal/issueflow/judge.go": 1},
		"EndVerdict":       {"internal/patrol/deputy_run.go": 1},
		"FreeVerdict":      {"internal/patrol/deputy_run.go": 3},
		"NoteDeputyAnswer": {"features/issues/issues.go": 1, "internal/patrol/host.go": 1},
		"runJudge":         {"internal/patrol/deputy_run.go": 1},
		"judgeArgs":        {"internal/patrol/ask.go": 1},
		"JudgeSettings":    {"internal/session/resolve.go": 1},
		"deputy.Verdict{":  {"internal/issueflow/judge.go": 1},
		// Who answers an ask.
		"AnswerDeputy": {"internal/issueflow/deputy.go": 1},
		"Answer()": {"internal/cli/hook.go": 1, "internal/cli/item.go": 1, "internal/patrol/answers.go": 6,
			"internal/web/answers.go": 1},
		"AnswerAskWord": {"internal/cli/area.go": 1},
		"tapAsk":        {"internal/patrol/commands.go": 2, "internal/patrol/reviewcmd.go": 1, "internal/patrol/reviewdesk.go": 1},
		"AnswerPicked":  {"internal/patrol/answers.go": 2, "internal/tracker/talk.go": 1, "internal/web/answers.go": 1},
		"AnswerTree":    {"internal/issueflow/phoneland.go": 1},
		"AnswerItemAsk": {"internal/patrol/answers.go": 2},
		"ReplyRow{": {"internal/area/ask.go": 1, "internal/area/check.go": 1, "internal/bus/delivery.go": 2,
			"internal/instruction/instruction.go": 1, "internal/patrol/ask.go": 1, "internal/proposal/proposal.go": 1,
			"internal/tasks/ask.go": 1, "internal/tracker/deputy.go": 1},
		// Who applies a proposal, and every other Apply.
		"Apply()": {"features/docker/power.go": 1, "features/security/security.go": 1, "internal/cli/proposal.go": 1,
			"internal/engine/apply.go": 2, "internal/engine/outside.go": 1, "internal/gate/replay.go": 1,
			"internal/issueflow/issues.go": 1, "internal/patrol/landfiles.go": 2, "internal/patrol/sections.go": 1},
		"answerApproval": {"internal/issueflow/approval.go": 2},
		"approvedOf":     {"internal/issueflow/approval.go": 1, "internal/issueflow/land.go": 1},
		"LandCover =":    {"internal/issueflow/approval.go": 1, "internal/issueflow/land/issue.go": 1},
		"Approved =":     {"internal/issueflow/approval.go": 2, "internal/reviews/reviews.go": 2},
		"LandStands =":   {"internal/issueflow/approval.go": 2},
		"Carried =":      {"internal/flow/issue.go": 1, "internal/issueflow/approval.go": 2},
		"DeputyVoid =":   {"internal/issueflow/approval.go": 2, "internal/issueflow/land/issue.go": 1},
		"GateReplay =": {"internal/issueflow/gatereplay.go": 2, "internal/issueflow/land/issue.go": 1, "internal/tracker/item.go": 1,
			"internal/web/preview.go": 1},
		// The gate's rules of the runner.
		"LaneHeld =":      {"internal/patrol/stepsettings.go": 1},
		"UnlistedCalls =": {"internal/patrol/stepsettings.go": 1},
		"laneHeld =":      {"internal/issueflow/runner.go": 1},
		"unlistedCalls =": {"internal/issueflow/runner.go": 1},
		// What a launch is built from.
		"stepSettings": {"internal/patrol/stepsettings.go": 2},
		"runnerSteps{": {"internal/patrol/runner.go": 1},
		"partWorker{":  {"internal/patrol/runnerdeps.go": 1},
		"issueflow.Build": {"internal/cli/issue.go": 1, "internal/cli/issuectl.go": 1, "internal/cli/item.go": 2, "internal/cli/part.go": 1,
			"internal/patrol/runner.go": 1},
		"LaunchSpec": {"internal/arearun/start.go": 2, "internal/engine/launch.go": 1, "internal/patrol/ask.go": 1,
			"internal/patrol/stepsettings.go": 1, "internal/release/rollout.go": 2,
			"internal/session/chat.go": 1, "internal/session/resolve.go": 5, "internal/tasks/commands.go": 1},
		"LaunchMCP": {"internal/arearun/start.go": 1, "internal/engine/launch.go": 1, "internal/session/resolve.go": 1},
		"claude.Launch": {"internal/arearun/start.go": 1, "internal/engine/launch.go": 1, "internal/patrol/ask.go": 1,
			"internal/release/rollout.go": 2, "internal/session/chat.go": 4, "internal/tasks/commands.go": 1},
		"StepArgs":     {"internal/engine/launch.go": 1},
		"StepArgv":     {"internal/engine/launch.go": 1, "internal/issueflow/pull.go": 1},
		"pullArgv":     {"internal/issueflow/steps.go": 1},
		"LaunchStep()": {"internal/engine/launch.go": 1, "internal/issueflow/steps.go": 1},
		"Launch{":      {"internal/engine/launch.go": 1, "internal/issueflow/steps.go": 1, "internal/session/chat.go": 5},
		"Detached()": {"internal/arearun/settle.go": 1, "internal/arearun/start.go": 1, "internal/engine/launch.go": 1,
			"internal/release/rollout.go": 1, "internal/session/headless.go": 1, "internal/tasks/commands.go": 1},
		"Exec()": {"internal/issueflow/checks/exec.go": 1, "internal/standby/standby.go": 1},
		"ExecTo": {"internal/session/session.go": 2},
		// What a child process is told of its session.
		`"PATROL_SESSION"`: {"internal/config/build.go": 1, "internal/gate/hook.go": 2, "internal/onbase/onbase.go": 1,
			"internal/session/session.go": 1, "internal/withdrafts/withdrafts.go": 1},
		"session.Env": {"internal/checkout/lane/gofmt.go": 1, "internal/checkprofile/checkprofile.go": 1, "internal/cli/instruction.go": 1,
			"internal/cli/make_long.go": 1, "internal/cli/reply.go": 1, "internal/cli/session.go": 1, "internal/engine/make.go": 1,
			"internal/issueflow/checks/checks.go": 1, "internal/partflow/devkube.go": 1, "internal/preview/steward.go": 1,
			"internal/vitestcmp/vitestcmp.go": 1},
		"detach": {"internal/cli/sys.go": 1, "internal/cli/task.go": 1, "internal/tasks/commands.go": 2},
		"startLongBuild": {"internal/cli/checkslint.go": 1, "internal/cli/checksvitest.go": 1, "internal/cli/make_long.go": 1,
			"internal/cli/profilepkg.go": 1},
	}
}

func TestRightUsesCatchAStrayOne(t *testing.T) {
	t.Parallel()

	const call = "package x\n\nfunc F(s S) { s.SetDeputyLevel(1) }\n"

	file := func(body string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(body)} }
	want := uses{"SetDeputyLevel": {"a/known.go": 1, "a/second.go": 1}}
	tree := fstest.MapFS{"a/known.go": file(call), "a/second.go": file(call), "a/known_test.go": file(call),
		"a/clean.go": file("package x\n\n// SetDeputyLevel is told of here.\ntype S interface{ SetDeputyLevel(n int) }\n")}

	got, err := rightUses(tree)
	noErrT(t, err)

	if d := got.drift(want); len(d) > 0 {
		t.Fatalf("a tree as pinned drifts: %q", d)
	}

	tree["a/stray.go"] = file(call)
	tree["a/second.go"] = file(call + "\nfunc G(s S) { f := s.SetDeputyLevel; f(3) }\n")
	delete(tree, "a/known.go")

	got, err = rightUses(tree)
	noErrT(t, err)

	if d := got.drift(want); len(d) != 3 {
		t.Errorf("drift %q, want the lost use, the second one and the stray one", d)
	}
}
