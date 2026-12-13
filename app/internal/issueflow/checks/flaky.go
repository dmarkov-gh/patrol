package checks

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"patrol/internal/tracker"
)

// flakyExcerpt is full fenced for an issue's body; past checkTailLines lines it saves full to a file the text names and
// keeps the earlier assertions and the tail.
func (r *Checks) flakyExcerpt(ctx context.Context, from int64, tree checkedTree, full string) string {
	lines := strings.Split(full, "\n")
	if len(lines) <= checkTailLines {
		return "```\n" + full + "\n```"
	}

	cut := len(lines) - checkTailLines
	text := "```\n" + strings.Join(append(assertions(lines[:cut]), lines[cut:]...), "\n") + "\n```"

	return text + r.flakySaved(ctx, from, tree, "The whole output", full)
}

// flakySaved saves full under tree's line and is the body's sentence that names its file under label; "" when it cannot save.
func (r *Checks) flakySaved(ctx context.Context, from int64, tree checkedTree, label, full string) string {
	path, err := r.saveFlaky(from, tree.line()+"\n"+full)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: #%d flaky log: %v", from, err)

		return ""
	}

	return "\n\n" + label + ": `" + path + "`."
}

// ansiCode is a terminal escape sequence vitest colours its output with.
var ansiCode = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// vitestHeader starts vitest's line naming a failed test or suite, ANSI stripped.
const vitestHeader = " FAIL  "

// vitestBlock collects the lines of one error block.
type vitestBlock struct {
	lines []string
	// own says a header of the block is the file's; headers, that only header lines are in it yet.
	own, headers bool
}

// add takes a line into the block, which only a header starts.
func (b *vitestBlock) add(line, file string) {
	name, header := strings.CutPrefix(line, vitestHeader)
	if b.lines == nil && !header {
		return
	}

	b.headers = header && (b.lines == nil || b.headers)
	b.own = b.own || b.headers && (name == file || strings.HasPrefix(name, file+" "))
	b.lines = append(b.lines, line)
}

// take ends the block, adding it to blocks when it is the file's and new.
func (b *vitestBlock) take(blocks []string) []string {
	if text := strings.TrimRight(strings.Join(b.lines, "\n"), "\n"); b.own && !slices.Contains(blocks, text) {
		blocks = append(blocks, text)
	}

	*b = vitestBlock{}

	return blocks
}

// vitestFailures are the file's error blocks from vitest's output, ANSI stripped; nil when none. A block starts at a
// run of headers that share one error, one of them the file's.
func vitestFailures(out, file string) []string {
	var (
		blocks []string
		block  vitestBlock
	)

	for l := range strings.Lines(ansiCode.ReplaceAllString(out, "")) {
		l = strings.TrimRight(l, "\r\n")
		if strings.HasPrefix(l, "⎯") || strings.HasPrefix(strings.TrimSpace(l), "Test Files ") {
			blocks = block.take(blocks)
		} else {
			block.add(l, file)
		}
	}

	return block.take(blocks)
}

// cutVitestBlock keeps the start of a block past checkTailLines lines, its headers and the error under them, and its
// end, the stack and code frame.
func cutVitestBlock(block string) (string, bool) {
	// errorLines is how many lines under the headers the start keeps at least; half is each end's usual share.
	const errorLines, half = 5, checkTailLines / 2

	lines := strings.Split(block, "\n")

	headers := 0
	for headers < len(lines) && strings.HasPrefix(lines[headers], vitestHeader) {
		headers++
	}

	head := max(half, headers+errorLines)
	if len(lines) <= max(checkTailLines, head+half) {
		return block, false
	}

	kept := append(slices.Clone(lines[:head]), fmt.Sprintf("… %d lines cut …", len(lines)-head-half))

	return strings.Join(append(kept, lines[len(lines)-half:]...), "\n"), true
}

// vitestExcerpt is the file's error blocks fenced for an issue's body, long ones cut and then saved whole; without one,
// it quotes nothing of out and saves it.
func (r *Checks) vitestExcerpt(ctx context.Context, from int64, tree checkedTree, out, file string) string {
	blocks := vitestFailures(out, file)
	if len(blocks) == 0 {
		return "The output has no error block for it." +
			r.flakySaved(ctx, from, tree, "The whole output", strings.TrimRight(out, "\n"))
	}

	shown := make([]string, len(blocks))
	cut := false

	for k, b := range blocks {
		text, short := cutVitestBlock(b)
		shown[k], cut = text, cut || short
	}

	text := "```\n" + strings.Join(shown, "\n\n") + "\n```"
	if cut {
		text += r.flakySaved(ctx, from, tree, "Its whole error blocks", strings.Join(blocks, "\n\n"))
	}

	return text
}

// checksOf names the checks a test failed in: an issue's, or main's for 0.
func checksOf(from int64) string {
	if from == 0 {
		return "patrol's checks of main"
	}

	return fmt.Sprintf("the checks of #%d", from)
}

func isVitestFile(name string) bool {
	return strings.HasSuffix(name, ".test.ts") || strings.HasSuffix(name, ".test.tsx")
}

// testPackages are the sorted packages test name failed in, by the events, else by out.
func testPackages(out string, events []byte, name string) []string {
	pkgs := slices.Collect(maps.Keys(failedIn(parseEvents(events), name)))

	if len(pkgs) == 0 {
		failed, _ := failedTests(out)

		for _, p := range failed {
			if slices.Contains(p.tests, name) {
				pkgs = append(pkgs, p.pkg)
			}
		}
	}

	slices.Sort(pkgs)

	return slices.Compact(pkgs)
}

// flakySubject names a flaky test in its issue's body, a go test with its packages.
func flakySubject(out string, events []byte, name string) (subject, unknown string) {
	if isVitestFile(name) || strings.Contains(name, "/") {
		return name, ""
	}

	switch pkgs := testPackages(out, events, name); len(pkgs) {
	case 0:
		return name, " Patrol could not tell its package from the output."
	case 1:
		return name + " of package `" + pkgs[0] + "`", ""
	default:
		return name + " of packages `" + strings.Join(pkgs, "`, `") + "`", ""
	}
}

// goFailure is the go test or package name's failure, uncut; pkg says it is a package's, which names no failed test.
func goFailure(out string, events []byte, name string) (full string, pkg bool) {
	if full, pkg = packageFailure(out, events, name); pkg {
		return full, true
	}

	if full = testOutput(events, name); full == "" {
		full = failureLines(out, name)
	}

	return full, false
}

// flakyFailure is the text that quotes a flaky test's failure in an issue's body or comment.
func (r *Checks) flakyFailure(ctx context.Context, from int64, tree checkedTree, out string, events []byte, name string) string {
	if isVitestFile(name) {
		return "\n\n" + r.vitestExcerpt(ctx, from, tree, out, name)
	}

	var note string

	full, pkg := goFailure(out, events, name)
	if pkg {
		note = " Its output has no `--- FAIL:` line, so it names no failed test."
	}

	return note + "\n\n" + r.flakyExcerpt(ctx, from, tree, full)
}

// flakyTest is a flaky name, the find it failed in and the settled issue a new one for it cites.
type flakyTest struct {
	name  string
	file  string
	found *flakyFound
	prior *issueRef
}

func (t *flakyTest) cameBack() string {
	if t.prior == nil {
		return ""
	}

	return fmt.Sprintf(" It came back after #%d (%s) settled.", t.prior.id, t.prior.title)
}

func flakyNames(tests []flakyTest) []string {
	names := make([]string, len(tests))
	for k := range tests {
		names[k] = tests[k].name
	}

	return names
}

// fixedBy is the newest settled issue with a commit that names the test, a merged one taken as its end; nil for none.
func fixedBy(refs []issueRef, name string) *issueRef {
	var fixed *issueRef

	for k := range refs {
		if _, named := refs[k].names(name); !named {
			continue
		}

		end := chainEnd(refs, &refs[k])
		if !end.open && end.realCommit() && (fixed == nil || end.id > fixed.id) {
			fixed = end
		}
	}

	return fixed
}

// repeatOf gives the issue t's failure repeats on, an open one or a settled one whose commit the checked HEAD lacks;
// for 0 the name is new and it sets the issue to cite.
func (r *Checks) repeatOf(ctx context.Context, tree checkedTree, refs []issueRef, t *flakyTest) int64 {
	open, merged, settled := namedBy(refs, t.name)

	switch {
	case open != nil:
		return open.id
	case len(merged) > 0:
		return merged[0].end.id
	}

	if t.file != "" {
		fileOpen, fileMerged, _ := namedBy(refs, t.file)

		switch {
		case fileOpen != nil:
			return fileOpen.id
		case len(fileMerged) > 0:
			return fileMerged[0].end.id
		}
	}

	if fixed := fixedBy(refs, t.name); fixed != nil {
		if in, known := r.fixIn(ctx, tree, fixed.sha); known && !in {
			return fixed.id
		}
	}

	t.prior = settled

	return 0
}

// fileFlaky takes the flaky tests of one checks run: it comments the repeats on the issues repeatOf gives, gathers the
// new vitest files in the UI load issue and files issues with load for the other new ones.
func (r *Checks) fileFlaky(ctx context.Context, from int64, tree checkedTree, found []*flakyFound, load string) {
	refs, err := r.issueRefs(ctx)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: #%d flaky tests: %v", from, err)

		return
	}

	var (
		fresh, ui []flakyTest
		targets   []int64
	)

	repeats := map[int64][]flakyTest{}
	seen := map[string]bool{}

	for _, f := range found {
		for _, n := range f.names {
			if seen[n] {
				continue
			}

			seen[n] = true
			t := flakyTest{name: n, file: f.files[n], found: f}

			id := r.repeatOf(ctx, tree, refs, &t)

			switch {
			case id == 0 && isVitestFile(n):
				ui = append(ui, t)

				continue
			case id == 0:
				fresh = append(fresh, t)

				continue
			}

			if repeats[id] == nil {
				targets = append(targets, id)
			}

			repeats[id] = append(repeats[id], t)
		}
	}

	for _, id := range targets {
		r.commentFlaky(ctx, from, tree, refs, id, repeats[id])
	}

	files, byFile, general := groupByFile(fresh)

	for _, file := range files {
		r.fileFresh(ctx, from, tree, refs, byFile[file], file, load)
	}

	if len(general) > 0 {
		r.fileFresh(ctx, from, tree, refs, general, "", load)
	}

	if len(ui) > 0 {
		r.fileUI(ctx, from, tree, refs, ui, load)
	}
}

// uiLoadIssue is the open, not landed issue that carries flakyUIMark or ends the merges of one that does; nil for none.
func uiLoadIssue(refs []issueRef) *issueRef {
	for k := range refs {
		if !slices.Contains(refs[k].flaky, flakyUIMark) {
			continue
		}

		if end := chainEnd(refs, &refs[k]); end.open && end.state != tracker.StateLanded {
			return end
		}
	}

	return nil
}

// fileUI adds the new flaky vitest files to the UI load issue, filing it when there is none.
func (r *Checks) fileUI(
	ctx context.Context, from int64, tree checkedTree, refs []issueRef, tests []flakyTest, load string,
) {
	names := flakyNames(tests)
	list := strings.Join(names, ", ")

	if ref := uiLoadIssue(refs); ref != nil {
		r.commentFlaky(ctx, from, tree, refs, ref.id, tests)

		if err := r.t.AddFlaky(ctx, ref.id, names); err != nil {
			r.e.Errorf(ctx, "runner-main", err, "steward: #%d flaky %s on #%d: %v", from, list, ref.id, err)
		}

		return
	}

	body := fmt.Sprintf("These UI test files failed only under the load of %s and passed when patrol ran them again, "+
		"so those checks passed: %s. They are one cause to fix together. Done when all of them, files added in comments "+
		"included, pass under that load.", checksOf(from), list) + r.flakySections(ctx, from, tree, refs, tests)

	r.fileFlakyIssue(ctx, from, tree, flakyUITitle, body, load, list, append(names, flakyUIMark))
}

// flakySections gives each test a `## name` section with its failure.
func (r *Checks) flakySections(
	ctx context.Context, from int64, tree checkedTree, refs []issueRef, tests []flakyTest,
) string {
	var sections strings.Builder

	for _, t := range tests {
		subject, unknown := flakySubject(t.found.out, t.found.events, t.name)
		fmt.Fprintf(&sections, "\n\n## %s\n\n%s.%s%s%s", t.name, subject, unknown, r.priorOf(ctx, tree, refs, &t),
			r.flakyFailure(ctx, from, tree, t.found.out, t.found.events, t.name))
	}

	return sections.String()
}

// fileFlakyIssue files a flaky issue that holds the names held, ending its body with the checked tree and load.
func (r *Checks) fileFlakyIssue(
	ctx context.Context, from int64, tree checkedTree, title, body, load, list string, held []string,
) {
	body += "\n\n" + tree.line()

	if load != "" {
		body += "\n\n" + load
	}

	if _, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginSteward,
		Title: title, Body: body, Flaky: held}); err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: #%d flaky %s: %v", from, list, err)
	}
}

// groupByFile splits tests by test file, the files in first-seen order, and those with no file.
func groupByFile(tests []flakyTest) (files []string, byFile map[string][]flakyTest, general []flakyTest) {
	byFile = map[string][]flakyTest{}

	for _, t := range tests {
		if t.file == "" {
			general = append(general, t)

			continue
		}

		if byFile[t.file] == nil {
			files = append(files, t.file)
		}

		byFile[t.file] = append(byFile[t.file], t)
	}

	return files, byFile, general
}

// commentFlaky adds the failures to issue id, in a comment that sends it back to no step.
func (r *Checks) commentFlaky(ctx context.Context, from int64, tree checkedTree, refs []issueRef, id int64, tests []flakyTest) {
	names := strings.Join(flakyNames(tests), ", ")

	var body strings.Builder

	fmt.Fprintf(&body, "Failed in %s and passed on patrol's rerun: %s.\n\n%s", checksOf(from), names, tree.line())

	if k := slices.IndexFunc(refs, func(o issueRef) bool { return o.id == id }); k >= 0 {
		body.WriteString(r.fixLine(ctx, tree, refs, &refs[k]))
	}

	for _, t := range tests {
		subject, unknown := flakySubject(t.found.out, t.found.events, t.name)
		fmt.Fprintf(&body, "\n\n%s.%s%s%s", subject, unknown, r.priorOf(ctx, tree, refs, &t),
			r.flakyFailure(ctx, from, tree, t.found.out, t.found.events, t.name))
	}

	if _, err := r.t.AddComment(ctx, id, tracker.RolePatrol, body.String(), 0); err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: #%d flaky %s on #%d: %v", from, names, id, err)
	}
}

// priorOf is what a new issue says of the settled one it cites.
func (r *Checks) priorOf(ctx context.Context, tree checkedTree, refs []issueRef, t *flakyTest) string {
	if t.prior == nil {
		return ""
	}

	return t.cameBack() + r.fixLine(ctx, tree, refs, t.prior)
}

// fileFresh files one issue for the new flaky tests, of test file when it is not "".
func (r *Checks) fileFresh(
	ctx context.Context, from int64, tree checkedTree, refs []issueRef, tests []flakyTest, file, load string,
) {
	names := flakyNames(tests)
	list := strings.Join(names, ", ")

	var title, body string

	if len(tests) == 1 && file == "" {
		t := &tests[0]
		subject, unknown := flakySubject(t.found.out, t.found.events, t.name)
		title = fmt.Sprintf(flakyTitle, t.name)
		body = fmt.Sprintf("%s failed in %s and passed when patrol ran it again alone, so those checks "+
			"passed.%s Done when it passes under the load of parallel checks.", subject, checksOf(from), unknown) +
			r.priorOf(ctx, tree, refs, t) + r.flakyFailure(ctx, from, tree, t.found.out, t.found.events, t.name)
	} else {
		title = fmt.Sprintf(flakySharedTitle, len(tests), checksOf(from))

		var sections strings.Builder

		if file != "" {
			title = fmt.Sprintf(flakyFileTitle, file)
			sections.WriteString(r.fileIntro(from, file, list))
		} else {
			fmt.Fprintf(&sections, "These tests failed in %s and passed when patrol ran them again alone, so those checks "+
				"passed: %s. Done when they pass under the load of parallel checks.", checksOf(from), list)
		}

		body = sections.String() + r.flakySections(ctx, from, tree, refs, tests)
	}

	held := names
	if file != "" {
		held = append(slices.Clone(names), file)
	}

	r.fileFlakyIssue(ctx, from, tree, title, body, load, list, held)
}

// fileIntro opens the body of a whole-file flaky issue.
func (r *Checks) fileIntro(from int64, file, list string) string {
	move := ""
	if r.sleepListed(file) {
		move = ": move it onto `testkit`/`synctest` and drop it from the allowlist of the `time.Sleep` source test"
	}

	return fmt.Sprintf("Tests of `%s` failed in %s and passed when patrol ran them again alone, so those "+
		"checks passed: %s. Done when the whole file passes under the load of parallel checks%s.",
		file, checksOf(from), list, move)
}

// sleepListed reports whether the `time.Sleep` source test still allows file to wait on real time.
func (r *Checks) sleepListed(file string) bool {
	src, err := os.ReadFile(filepath.Join(r.paths.Root, "app", "internal", "featurelist", "sleep_test.go"))
	if err != nil {
		return false
	}

	_, block, found := strings.Cut(string(src), "var sleepAllowlist = []string{")
	if !found {
		return false
	}

	block, _, found = strings.Cut(block, "\n}")

	return found && strings.Contains(block, strconv.Quote(strings.TrimPrefix(file, "app/")))
}

// fileMainRed files the issue that fixes main unless an open one was filed for or names one of the tests, and says which one.
func (r *Checks) fileMainRed(ctx context.Context, from int64, short string, names []string, log string) string {
	refs, err := r.issueRefs(ctx)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: #%d main red: %v", from, err)

		return noFix
	}

	for k := range refs {
		ref := &refs[k]
		if ref.open && slices.ContainsFunc(names, func(n string) bool {
			return slices.Contains(ref.mainRed, n) || strings.Contains(ref.title, n)
		}) {
			return "an open issue names them: " + ref.title
		}
	}

	body := fmt.Sprintf("The checks of #%d failed, and the same tests fail on main at %s. Issues whose checks fail only "+
		"this way wait until main moves.\n\n%s", from, short, log)
	if from == 0 {
		body = fmt.Sprintf("Patrol's checks of main failed at %s.\n\n%s", short, log)
	}

	id, err := r.t.File(ctx, &tracker.NewItem{Category: tracker.CategoryBug, Origin: tracker.OriginSteward,
		Title: mainRedTitle + strings.Join(names, ", "), Body: body, MainRed: names})
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: #%d main red: %v", from, err)

		return noFix
	}

	if from == 0 {
		if serr := r.t.SetMainFiled(ctx, id); serr != nil {
			r.e.Errorf(ctx, "runner-main", serr, "steward: main red #%d: %v", id, serr)
		}
	}

	return fmt.Sprintf("#%d fixes main", id)
}

// takeFiled is the id of the main-red issue the last main run filed, once; 0 for none.
func (r *Checks) takeFiled(ctx context.Context) int64 {
	id, err := r.t.TakeMainFiled(ctx)
	if err != nil {
		r.e.Errorf(ctx, "runner-main", err, "steward: main red: %v", err)
	}

	return id
}
