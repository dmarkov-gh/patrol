package checks

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"patrol/internal/checkout"
	"patrol/internal/engine"
	"patrol/internal/proc"
	"patrol/internal/tracker"
)

const (
	// mainRedTitle starts the title patrol files the issue for tests that fail on main with.
	mainRedTitle = "Fix the tests that fail on main: "
	// flakyTitle is the title of the issue patrol files for a test that failed once and passed on its rerun.
	flakyTitle = "Make %s stable under load"
	// flakySharedTitle is the title of the one issue for several such tests of one checks run.
	flakySharedTitle = "Make %d tests stable under load, from %s"
	// flakyFileTitle is the title of the one issue for the flaky tests of one test file.
	flakyFileTitle = "Make tests of %s stable under load"
	// flakyUITitle is the title of the one issue for the vitest files that fail only under load.
	flakyUITitle = "Make UI tests stable under load"
	// flakyUIMark is the flaky name that marks that issue.
	flakyUIMark = "ui-tests-under-load"
	noFix       = "no issue filed for it"
	// goTestTimeout pairs with the -timeout of the Makefile's app-test.
	goTestTimeout = "14m"
)

// failedPkg is a go test package that failed and its top-level tests that did; none for a panic or TestMain failure.
type failedPkg struct {
	pkg   string
	tests []string
}

// failedTests reads go test's failures from a command's output; false when no package failed or one did not build.
func failedTests(out string) ([]failedPkg, bool) {
	var (
		pkgs  []failedPkg
		tests []string
	)

	for l := range strings.Lines(out) {
		f := strings.Fields(l)

		switch {
		case strings.HasPrefix(l, "--- FAIL: ") && len(f) >= 3:
			tests = append(tests, f[2])
		case len(f) >= 3 && f[0] == "FAIL" && strings.Contains(l, "\t"):
			if strings.HasPrefix(f[2], "[") {
				return nil, false
			}

			pkgs, tests = append(pkgs, failedPkg{pkg: f[1], tests: tests}), nil
		}
	}

	return pkgs, len(pkgs) > 0
}

func failedNames(pkgs []failedPkg) []string {
	var names []string

	for _, p := range pkgs {
		if len(p.tests) == 0 {
			names = append(names, p.pkg)
		}

		names = append(names, p.tests...)
	}

	return names
}

// flakyFound is the tests a rerun cleared, with the output and test events of the run they failed in.
type flakyFound struct {
	names  []string
	out    string
	events []byte
	// files maps a go test's name to its test file, relative to the worktree root; a name with none is not in it.
	files map[string]string
}

// testFile is the *_test.go file of package pkg under wt's app/ that declares test name, "" when none does.
func testFile(wt, pkg, name string) string {
	rel, ok := strings.CutPrefix(pkg, "patrol")
	if !ok || (rel != "" && !strings.HasPrefix(rel, "/")) {
		return ""
	}

	dir := filepath.Join("app", strings.TrimPrefix(rel, "/"))

	entries, err := os.ReadDir(filepath.Join(wt, dir))
	if err != nil {
		return ""
	}

	top, _, _ := strings.Cut(name, "/")
	decl := []byte("\nfunc " + top + "(")

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}

		src, err := os.ReadFile(filepath.Join(wt, dir, e.Name()))
		if err == nil && bytes.Contains(src, decl) {
			return filepath.Join(dir, e.Name())
		}
	}

	return ""
}

// fileOfTests maps each test of pkgs to its test file.
func fileOfTests(wt string, pkgs []failedPkg) map[string]string {
	files := map[string]string{}

	for _, p := range pkgs {
		for _, n := range p.tests {
			if _, done := files[n]; done {
				continue
			}

			if f := testFile(wt, p.pkg, n); f != "" {
				files[n] = f
			}
		}
	}

	return files
}

// blame reruns failed go tests: a pass marks the checks passed and returns the flaky ones to file, a failure main
// shares marks main red; any other stays the change's and returns the tests that failed again.
func (r *Checks) blame(
	ctx context.Context, i *tracker.Item, wt string, outs []string, events []byte, end *tracker.End,
) (*flakyFound, []Broken) {
	var pkgs []failedPkg

	for _, out := range outs {
		p, ok := failedTests(out)
		if !ok {
			return nil, nil
		}

		pkgs = append(pkgs, p...)
	}

	names := failedNames(pkgs)
	all := strings.Join(outs, "\n")

	pass, broken, err := r.testsPass(ctx, wt, pkgs)
	if pass {
		end.Result, end.Output.Flaky = tracker.ResPassed, names
		end.Output.Report = rerunReport + strings.Join(names, ", ")

		return &flakyFound{names: names, out: all, events: events, files: fileOfTests(wt, pkgs)}, nil
	}

	if signalled, ok := errors.AsType[*signalledError](err); ok {
		end.Result, end.Output.Report = tracker.ResBlocked, signalledRerun(signalled)

		return nil, nil
	}

	if engine.WasCut(ctx) {
		return nil, nil
	}

	for k := range broken {
		broken[k].Text, _ = goFailure(all, events, broken[k].Name)
	}

	if len(i.MainRed) > 0 {
		return nil, broken
	}

	head, err := r.host.MainHead(ctx)
	if err != nil {
		return nil, broken
	}

	red := r.mainFailures(ctx, head, pkgs)

	switch {
	case engine.WasCut(ctx):
		return nil, nil
	case len(red.names) == 0:
		return nil, broken
	}

	short := head[:min(len(head), shortSHA)]
	section := mainRerunSection(r.unstashFailed(ctx, i.ID), red, end.Output.Runs) + "\nThe failed run is this issue's."
	fix := r.fileMainRed(ctx, i.ID, short, red.names, section)
	end.Output.MainRed = head
	end.Output.Report = fmt.Sprintf("main %s fails the same tests: %s; %s; the issue waits until main moves", short,
		strings.Join(red.names, ", "), fix)

	return nil, nil
}

// Broken is a go test that failed again on patrol's rerun: its test file, "" when none is found, and its failure
// text from the first run.
type Broken struct{ Name, File, Text string }

const (
	shortSHA = 10
	// uiTestScript is the npm script that runs vitest.
	uiTestScript = "test"
	// uiFailedSteps starts the line ui/check.mjs names its failed npm scripts on.
	uiFailedSteps = "failed steps:"
	// rerunPassed starts the report of checks a rerun cleared, before the flaky names.
	rerunReport = "passed on a rerun of the failed tests: "
)

// onlyVitestFailed says out's last failed-steps line names vitest's step and no other.
func onlyVitestFailed(out string) bool {
	var steps []string

	for l := range strings.Lines(out) {
		if rest, ok := strings.CutPrefix(l, uiFailedSteps); ok {
			steps = strings.Fields(rest)
		}
	}

	return len(steps) > 0 && !slices.ContainsFunc(steps, func(s string) bool { return s != uiTestScript })
}

// uiArgv runs the vitest files in dir's page.
func uiArgv(dir string, files []string) []string {
	return append([]string{"npm", "--prefix", filepath.Join(dir, "ui"), "run", uiTestScript, "--"}, files...)
}

// uiFlaky says the red vitest files, the only thing that failed in out, pass when run once more in dir.
func (r *Checks) uiFlaky(ctx context.Context, dir, out string, files []string) (bool, error) {
	if len(files) == 0 || !onlyVitestFailed(out) {
		return false, nil
	}

	if err := ctx.Err(); err != nil {
		return false, err //nolint:wrapcheck // the ctx's own end
	}

	exit, err := r.checkExec(ctx, dir, uiArgv(dir, files), io.Discard)

	return err == nil && exit == 0, err
}

// signalledRerun is the report of a rerun of failed tests that e shows ended by a foreign signal.
func signalledRerun(e *signalledError) string {
	return signalledWhy + "the rerun of the failed tests: " + e.line
}

// testsPass runs the failed tests again in dir's app module, one package at a time, and returns the named ones that
// failed again; a run that did not end by itself returns none, and its error only before any package failed.
func (r *Checks) testsPass(ctx context.Context, dir string, pkgs []failedPkg) (bool, []Broken, error) {
	pass := true

	var broken []Broken

	for _, p := range pkgs {
		var out bytes.Buffer

		exit, err := r.checkExec(ctx, dir, testArgv(dir, p), &out)
		if err != nil {
			if !pass {
				err = nil
			}

			return false, nil, err
		}

		if exit == 0 {
			continue
		}

		pass = false

		if len(p.tests) == 0 {
			continue
		}

		for _, n := range redNames(out.String(), p) {
			broken = append(broken, Broken{Name: n, File: testFile(dir, p.pkg, n)})
		}
	}

	return pass, broken, nil
}

// testArgv runs p's failed tests, or all of p without one, in dir's app module.
func testArgv(dir string, p failedPkg) []string {
	argv := []string{"go", flagDir, filepath.Join(dir, "app"), "test", "-trimpath", proc.TestTags, "-count=1", "-timeout", goTestTimeout}
	if len(p.tests) > 0 {
		argv = append(argv, "-run", "^("+strings.Join(p.tests, "|")+")$")
	}

	return append(argv, p.pkg)
}

// mainFailed is the failed names main's head fails too, and the output of its runs that show them.
type mainFailed struct {
	names []string
	out   string
}

// mainFailures runs the failed packages on main's head; each head and set of tests runs once, one at a time.
func (r *Checks) mainFailures(ctx context.Context, head string, pkgs []failedPkg) mainFailed {
	r.cutLint()
	r.mainMu.Lock()
	defer r.mainMu.Unlock()

	key := head + " " + strings.Join(failedNames(pkgs), " ")
	if red, ok := r.mainReds[key]; ok {
		return red
	}

	dir, err := r.mainTree(ctx, head)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: main worktree: %v", err)

		return mainFailed{}
	}

	var red mainFailed

	for _, p := range pkgs {
		var out bytes.Buffer

		exit, err := r.checkExec(ctx, dir, testArgv(dir, p), &out)
		// A run that did not end by itself says nothing of main.
		if err != nil || ctx.Err() != nil || engine.WasCut(ctx) {
			return mainFailed{}
		}

		if exit == 0 {
			continue
		}

		if names := redNames(out.String(), p); len(names) > 0 {
			red.names = append(red.names, names...)
			red.out += strings.TrimRight(out.String(), "\n") + "\n"
		}
	}

	r.mainReds[key] = red

	return red
}

// redNames are p's failed names that out, a failed run of p, shows failing; none when p did not build or is missing.
func redNames(out string, p failedPkg) []string {
	ran, ok := failedTests(out)
	if !ok {
		return nil
	}

	if len(p.tests) == 0 {
		if slices.ContainsFunc(ran, func(o failedPkg) bool { return o.pkg == p.pkg }) {
			return []string{p.pkg}
		}

		return nil
	}

	failed := failedNames(ran)

	return slices.DeleteFunc(slices.Clone(p.tests), func(n string) bool { return !slices.Contains(failed, n) })
}

// uiNote adds to the report of a failed command the vitest files that failed and whether they are red on main too; the result stays.
func (r *Checks) uiNote(ctx context.Context, wt string, end *tracker.End, at int) {
	if ctx.Err() != nil || engine.WasCut(ctx) || at >= len(end.Output.Runs) || len(end.Output.Runs[at].Red) == 0 {
		return
	}

	files := end.Output.Runs[at].Red
	note := "; vitest failed: " + strings.Join(files, ", ")

	red, head, err := r.blameUI(ctx, wt, files)

	switch {
	case err != nil:
		note += "; could not check main: " + err.Error()
	case red:
		note += "; red on main " + head[:min(len(head), shortSHA)]
	default:
		note += "; red only on the branch"
	}

	end.Output.Report += note
}

// blameUI runs the vitest files on main's head; each head and set of files runs once, one at a time.
func (r *Checks) blameUI(ctx context.Context, _ string, files []string) (red bool, head string, err error) {
	head, err = r.host.MainHead(ctx)
	if err != nil {
		return false, "", err
	}

	r.cutLint()
	r.mainMu.Lock()
	defer r.mainMu.Unlock()

	key := "ui " + head + " " + strings.Join(files, " ")
	if pass, ok := r.mainRuns[key]; ok {
		return !pass, head, nil
	}

	dir, err := r.mainTree(ctx, head)
	if err != nil {
		return false, head, err
	}

	if merr := r.host.Modules(ctx, dir); merr != nil {
		return false, head, merr
	}

	exit, err := r.checkExec(ctx, dir, uiArgv(dir, files), io.Discard)
	if err != nil {
		return false, head, err
	}

	if ctx.Err() == nil {
		r.mainRuns[key] = exit == 0
	}

	return exit != 0, head, nil
}

// mainTree is a worktree at main's head, apart from the live checkout the user edits.
func (r *Checks) mainTree(ctx context.Context, head string) (string, error) {
	dir := filepath.Join(r.paths.Work, "issues", "main")

	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		if err := checkout.Prune(ctx, r.paths.Root); err != nil {
			return "", err
		}

		return dir, checkout.Add(ctx, r.paths.Root, dir, checkout.Detached, "", head)
	}

	if _, err := proc.Git(ctx, dir, "checkout", "--detach", "--force", head); err != nil {
		return "", err
	}

	_, err := proc.Git(ctx, dir, "clean", "-fdq")

	return dir, err
}

// checkedTree is the tree a checks run ran on; an empty head could not be read.
type checkedTree struct {
	head                string
	edits, editsUnknown bool
}

func (r *Checks) readTree(ctx context.Context, dir string) checkedTree {
	head, err := proc.Git(ctx, dir, "rev-parse", "HEAD")
	if err != nil {
		return checkedTree{}
	}

	// status's index refresh takes index.lock and fails a concurrent `git add -A` of the lane, a gate replay's among them.
	status, err := proc.GitEnv(ctx, dir, []string{"GIT_OPTIONAL_LOCKS=0"}, "status", "--porcelain")

	return checkedTree{head: head, edits: status != "", editsUnknown: err != nil}
}

// line is the sentence of a flaky report and its saved log that names the tree.
func (t checkedTree) line() string {
	switch {
	case t.head == "":
		return "Patrol could not read the checked HEAD."
	case t.editsUnknown:
		return "Checked HEAD: " + t.head + "; patrol could not tell whether uncommitted changes lay on top."
	case t.edits:
		return "Checked HEAD: " + t.head + " with uncommitted changes on top."
	}

	return "Checked HEAD: " + t.head + "."
}

// fixLine says whether the commit of the issue ref's merges end in is in the checked HEAD; "" without a commit.
func (r *Checks) fixLine(ctx context.Context, tree checkedTree, refs []issueRef, ref *issueRef) string {
	end := chainEnd(refs, ref)
	if !end.realCommit() {
		return ""
	}

	lead := fmt.Sprintf(" The fix of #%d, commit %s,", end.id, end.sha)
	unknown := fmt.Sprintf(" Patrol cannot tell whether the fix of #%d, commit %s, is in the checked HEAD.", end.id, end.sha)

	in, known := r.fixIn(ctx, tree, end.sha)

	switch {
	case !known:
		return unknown
	case in:
		return lead + " is in the checked HEAD."
	}

	return lead + " is not in the checked HEAD."
}

// fixIn says whether commit sha is in the checked HEAD; known is false when git cannot tell or the HEAD was not read.
func (r *Checks) fixIn(ctx context.Context, tree checkedTree, sha string) (in, known bool) {
	if tree.head == "" {
		return false, false
	}

	_, err := proc.Git(ctx, r.paths.Root, "merge-base", "--is-ancestor", sha, tree.head)

	return err == nil, err == nil || proc.ExitCode(err) == 1
}

// issueRef is an issue of any state, as much as the filers match on.
type issueRef struct {
	id             int64
	title, body    string
	state          tracker.State
	open           bool
	mergedInto     int64
	sha            string
	mainRed, flaky []string
}

// issueRefs lists the issues of every state.
func (r *Checks) issueRefs(ctx context.Context) ([]issueRef, error) {
	list, err := r.t.List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}})
	if err != nil {
		return nil, err
	}

	refs := make([]issueRef, 0, len(list))
	for k := range list {
		i := &list[k]
		refs = append(refs, issueRef{id: i.ID, title: i.Title, body: i.Body, state: i.State, open: i.Open(),
			mergedInto: i.MergedInto, sha: i.SHA, mainRed: i.MainRed, flaky: i.Flaky})
	}

	return refs, nil
}

// HoldsToken says text has name with no letter, digit or `_` on either side.
func HoldsToken(text, name string) bool {
	word := func(c rune) bool { return c == '_' || unicode.IsLetter(c) || unicode.IsDigit(c) }

	for at := 0; ; {
		k := strings.Index(text[at:], name)
		if k < 0 {
			return false
		}

		start := at + k
		before, _ := utf8.DecodeLastRuneInString(text[:start])
		after, _ := utf8.DecodeRuneInString(text[start+len(name):])

		if !word(before) && !word(after) {
			return true
		}

		at = start + 1
	}
}

// chainEnd is the issue ref's merges end in, ref itself when it is not merged.
func chainEnd(refs []issueRef, ref *issueRef) *issueRef {
	// The bound ends a cycle.
	for range refs {
		if ref.state != tracker.StateMerged {
			break
		}

		k := slices.IndexFunc(refs, func(o issueRef) bool { return o.id == ref.mergedInto })
		if k < 0 {
			break
		}

		ref = &refs[k]
	}

	return ref
}

// mergedMatch is a merged issue that names a test and the open issue its merges end in.
type mergedMatch struct{ from, end *issueRef }

// names says the issue was filed for the test, or else whether its title names it.
func (ref *issueRef) names(name string) (filed, named bool) {
	filed = slices.Contains(ref.flaky, name)

	return filed, filed || HoldsToken(ref.title, name)
}

// realCommit says the issue has a commit git can look for.
func (ref *issueRef) realCommit() bool {
	return ref.sha != "" && !strings.HasPrefix(ref.sha, engine.LocalSHAPrefix)
}

// namedBy gives the open issue that names the test, one filed for it before one whose title does; else the merged ones
// that name it and end open, newest first, and the newest settled issue that does, a merged one taken as its end.
func namedBy(refs []issueRef, name string) (open *issueRef, merged []mergedMatch, settled *issueRef) {
	var titled *issueRef

	for k := range refs {
		ref := &refs[k]

		filed, named := ref.names(name)
		if !named {
			continue
		}

		end := chainEnd(refs, ref)

		switch {
		case ref.open && filed:
			return ref, nil, nil
		case ref.open:
			titled = cmp.Or(titled, ref)
		case end.open:
			merged = append(merged, mergedMatch{from: ref, end: end})
		case settled == nil || end.id > settled.id:
			settled = end
		}
	}

	if titled != nil {
		return titled, nil, nil
	}

	slices.SortFunc(merged, func(a, b mergedMatch) int { return cmp.Compare(b.from.id, a.from.id) })

	return nil, merged, settled
}

// failureLines is name's `--- FAIL:` line with the lines indented under it, else the whole output.
func failureLines(out, name string) string {
	var block []string

	for l := range strings.Lines(out) {
		l = strings.TrimRight(l, "\n")

		switch {
		case block == nil:
			if f := strings.Fields(l); strings.HasPrefix(l, "--- FAIL: ") && len(f) >= 3 && f[2] == name {
				block = []string{l}
			}
		case strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t"):
			block = append(block, l)
		default:
			return strings.Join(block, "\n")
		}
	}

	if block == nil {
		return strings.TrimRight(out, "\n")
	}

	return strings.Join(block, "\n")
}

// packageResult is the line go test ends a package's output with.
var packageResult = regexp.MustCompile(`^(ok|FAIL|\?) *\t`)

// packageFailure is the output of the failed package name alone; false when out has no `FAIL\tname\t` line.
func packageFailure(out string, events []byte, name string) (string, bool) {
	var (
		block, own []string
		failed     bool
	)

	for l := range strings.Lines(out) {
		block = append(block, l)

		if !packageResult.MatchString(l) {
			continue
		}

		if strings.HasPrefix(l, "FAIL\t"+name+"\t") {
			own, failed = block, true

			break
		}

		block = nil
	}

	if !failed {
		return "", false
	}

	var fromEvents []string

	for _, e := range parseEvents(events) {
		if e.Package == name && e.Action == actOutput && !isTestMarker(e.Output) {
			fromEvents = append(fromEvents, e.Output)
		}
	}

	if len(fromEvents) > 0 {
		own = fromEvents
	}

	return strings.TrimRight(strings.Join(own, ""), "\n"), true
}

// assertionLine is a line go test starts a test's log or assertion message with.
var assertionLine = regexp.MustCompile(`_test\.go:\d+:`)

// assertions are the `_test.go:N:` lines, each with the more deeply indented lines that continue it.
func assertions(lines []string) []string {
	out := make([]string, 0, len(lines))
	under := -1

	for _, l := range lines {
		indent := len(l) - len(strings.TrimLeft(l, " \t"))

		switch {
		case assertionLine.MatchString(l):
			under = indent
		case under < 0 || indent <= under:
			under = -1

			continue
		}

		out = append(out, l)
	}

	return out
}
