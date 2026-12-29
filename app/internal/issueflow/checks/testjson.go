package checks

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"math"
	"os"
	"slices"
	"strings"

	"patrol/internal/tracker"
)

// slowTests is how many of a command's slowest tests its log and CheckRun keep.
const slowTests = 15

// slowFiles is how many of a command's slowest vitest files its log shows.
const slowFiles = 10

// testFiles are the files a checks command writes its go test JSON, go build trace, vitest times and ui-check
// script times to.
type testFiles struct{ json, trace, vitest, ui string }

// testData is what a checks command wrote to its testFiles.
type testData struct{ events, trace, vitest, ui []byte }

type testFilesKey struct{}

func withTestFiles(ctx context.Context, f testFiles) context.Context {
	return context.WithValue(ctx, testFilesKey{}, f)
}

func testFilesOf(ctx context.Context) testFiles {
	f, _ := ctx.Value(testFilesKey{}).(testFiles)

	return f
}

// readTestFiles reads the files; a missing one is nil.
func readTestFiles(f testFiles) (data testData) {
	if f.json != "" {
		data.events, _ = os.ReadFile(f.json)
	}

	if f.trace != "" {
		data.trace, _ = os.ReadFile(f.trace)
	}

	if f.vitest != "" {
		data.vitest, _ = os.ReadFile(f.vitest)
	}

	if f.ui != "" {
		data.ui, _ = os.ReadFile(f.ui)
	}

	return data
}

// scriptRuns are the ui-check scripts of check.mjs's JSON array; empty or bad JSON is nil.
func scriptRuns(data []byte) []tracker.ScriptRun {
	var out []tracker.ScriptRun

	if json.Unmarshal(data, &out) != nil {
		return nil
	}

	return out
}

// vitestFiles are the files of the vitest reporter's JSON array, slowest first; bad JSON is nil.
func vitestFiles(data []byte) []tracker.FileTime {
	var out []tracker.FileTime

	if json.Unmarshal(data, &out) != nil {
		return nil
	}

	slices.SortStableFunc(out, func(a, b tracker.FileTime) int { return cmp.Compare(b.Duration, a.Duration) })

	return out
}

// failedFiles are the sorted files of the vitest reporter's JSON that failed; bad JSON is nil.
func failedFiles(vitest []byte) []string {
	var all []tracker.FileTime

	if json.Unmarshal(vitest, &all) != nil {
		return nil
	}

	var out []string

	for _, f := range all {
		if f.Failed {
			out = append(out, f.File)
		}
	}

	slices.Sort(out)

	return out
}

// testEvent is a line of go test -json.
//
//nolint:tagliatelle // go test wire format
type testEvent struct {
	Action      string  `json:"Action"`
	Package     string  `json:"Package"`
	Test        string  `json:"Test"`
	Output      string  `json:"Output"`
	Elapsed     float64 `json:"Elapsed"`
	FailedBuild string  `json:"FailedBuild"`
}

const (
	actPass   = "pass"
	actFail   = "fail"
	actOutput = "output"
	actSkip   = "skip"
	actStart  = "start"
	actRun    = "run"
)

// ended says the event closes a test or package.
func (e *testEvent) ended() bool {
	return e.Action == actPass || e.Action == actFail
}

// parseEvents reads the JSON lines of go test, skipping those that do not parse.
func parseEvents(events []byte) []testEvent {
	var out []testEvent

	for l := range bytes.Lines(events) {
		var e testEvent
		if json.Unmarshal(l, &e) == nil && e.Action != "" {
			out = append(out, e)
		}
	}

	return out
}

// failedLines are the lines of go test -json of the packages and tests that failed or did not finish, and those with
// no package or that do not parse; nil when none is left.
func failedLines(events []byte) []byte {
	type key struct{ pkg, test string }

	var (
		lines  [][]byte
		keys   []key
		failed = map[key]bool{}
		passed = map[key]bool{}
	)

	for l := range bytes.Lines(events) {
		var e testEvent
		if json.Unmarshal(l, &e) != nil {
			e = testEvent{}
		}

		k := key{e.Package, e.Test}

		lines, keys = append(lines, l), append(keys, k)

		switch e.Action {
		case actFail:
			failed[k] = true
		case actPass, actSkip:
			passed[k] = true
		case actRun, actStart:
			passed[k] = false
		}
	}

	var out []byte

	for n, l := range lines {
		if k := keys[n]; k.pkg == "" || failed[k] || !passed[k] {
			out = append(out, l...)
		}
	}

	return out
}

// cachedPackages are the packages whose results go test took from its cache.
func cachedPackages(evs []testEvent) map[string]bool {
	cached := map[string]bool{}

	for _, e := range evs {
		if e.Test == "" && e.Action == actOutput && strings.Contains(e.Output, "(cached)") {
			cached[e.Package] = true
		}
	}

	return cached
}

// slowestTests are the n slowest top-level tests that passed or failed, not of cached packages, slowest first.
func slowestTests(events []byte, n int) []tracker.TestTime {
	var out []tracker.TestTime

	evs := parseEvents(events)
	cached := cachedPackages(evs)

	for _, e := range evs {
		if e.Test != "" && !strings.Contains(e.Test, "/") && e.ended() && !cached[e.Package] {
			out = append(out, tracker.TestTime{Pkg: e.Package, Test: e.Test, Seconds: roundMillis(e.Elapsed)})
		}
	}

	slices.SortStableFunc(out, func(a, b tracker.TestTime) int { return cmp.Compare(b.Seconds, a.Seconds) })

	return out[:min(n, len(out))]
}

// packageTimes are the packages whose tests ran, not cached ones, with their run seconds from the events and their
// build and link seconds from the trace; a trace that is missing or does not match leaves those 0.
func packageTimes(events, trace []byte) []tracker.PackageTime {
	var (
		out   []tracker.PackageTime
		end   = map[string]float64{}
		order []string
	)

	evs := parseEvents(events)
	cached := cachedPackages(evs)

	for _, e := range evs {
		if e.Test == "" && e.ended() {
			if _, ok := end[e.Package]; !ok {
				order = append(order, e.Package)
			}

			end[e.Package] = e.Elapsed
		}
	}

	build, link := traceTimes(trace)

	for _, p := range order {
		if cached[p] {
			continue
		}

		out = append(out, tracker.PackageTime{
			Pkg: p, Build: roundMillis(build[p]), Link: roundMillis(link[p]), Run: roundMillis(end[p]),
		})
	}

	return out
}

type actionKey struct {
	name string
	tid  int
}

// traceTimes are the build and link seconds per package from go test's -debug-trace, a Chrome trace of B and E events
// one per line, its closing bracket possibly missing; lines that do not parse are skipped.
func traceTimes(trace []byte) (build, link map[string]float64) {
	build, link = map[string]float64{}, map[string]float64{}
	begun := map[actionKey]float64{}

	for l := range bytes.Lines(trace) {
		var e struct {
			Name string  `json:"name"`
			Ph   string  `json:"ph"`
			Ts   float64 `json:"ts"`
			Tid  int     `json:"tid"`
		}

		if json.Unmarshal(bytes.TrimLeft(bytes.TrimSpace(l), ",[]"), &e) != nil {
			continue
		}

		inner, ok := strings.CutPrefix(e.Name, "Executing action (")
		if !ok {
			continue
		}

		inner = strings.TrimSuffix(inner, ")")
		key := actionKey{inner, e.Tid}

		switch e.Ph {
		case "B":
			begun[key] = e.Ts
		case "E":
			start, ok := begun[key]
			if !ok {
				continue
			}

			delete(begun, key)
			addAction(build, link, inner, (e.Ts-start)/microsPerSec)
		}
	}

	return build, link
}

// addAction adds secs to the package a `build PKG`, `build PKG [PKG.test]`, `build PKG.test` or `link PKG.test` action is of.
func addAction(build, link map[string]float64, action string, secs float64) {
	verb, rest, _ := strings.Cut(action, " ")

	switch verb {
	case "build":
		if strings.HasPrefix(rest, "check cache ") {
			return
		}

		rest, _, _ = strings.Cut(rest, " [")
		build[strings.TrimSuffix(rest, ".test")] += secs
	case "link":
		link[strings.TrimSuffix(rest, ".test")] += secs
	}
}

func roundMillis(s float64) float64 {
	return math.Round(s*millis) / millis
}

const (
	microsPerSec = 1e6
	millis       = 1000
)

// testOutput is the output of top-level test name and its subtests, from the packages where name failed; "" when none.
func testOutput(events []byte, name string) string {
	evs := parseEvents(events)
	failed := failedIn(evs, name)

	var sb strings.Builder

	for _, e := range evs {
		if e.Action == actOutput && failed[e.Package] && (e.Test == name || strings.HasPrefix(e.Test, name+"/")) {
			sb.WriteString(e.Output)
		}
	}

	var lines []string

	for l := range strings.Lines(sb.String()) {
		if !isTestMarker(l) {
			lines = append(lines, l)
		}
	}

	return strings.TrimRight(strings.Join(lines, ""), "\n")
}

// FailureTests is how many failed tests' output a failureReport shows.
const FailureTests = 10

// failedHead opens the block of a log that lists a package and its failed tests per line, up to a blank line.
const failedHead = "failed tests:"

// LoggedFailures are the failed top-level go tests a stored checks log names, sorted.
func LoggedFailures(log string) []string {
	var (
		names  []string
		listed bool
	)

	for l := range strings.Lines(log) {
		f := strings.Fields(l)

		switch {
		case strings.TrimSpace(l) == failedHead:
			listed = true
		case len(f) == 0:
			listed = false
		case listed:
			names = append(names, f[1:]...)
		case strings.HasPrefix(l, "--- FAIL: ") && len(f) >= 3 && !strings.Contains(f[2], "/"):
			names = append(names, f[2])
		}
	}

	slices.Sort(names)

	return slices.Compact(names)
}

// failureReport lists every failed package with its failed top-level tests, then the output of the first FailureTests;
// it is "" when no test is named. complete is false when a package did not build or names no failed test.
func failureReport(events []byte) (report string, complete bool) {
	pkgs, complete := failedEvents(parseEvents(events))

	var (
		sb    strings.Builder
		names []string
	)

	sb.WriteString(failedHead + "\n")

	for _, p := range pkgs {
		if len(p.tests) == 0 {
			complete = false
		}

		names = append(names, p.tests...)
		sb.WriteString(strings.TrimSpace(p.pkg+" "+strings.Join(p.tests, " ")) + "\n")
	}

	if len(names) == 0 {
		return "", complete
	}

	shown := map[string]bool{}

	for _, n := range names[:min(FailureTests, len(names))] {
		if !shown[n] {
			shown[n] = true

			sb.WriteString("\n" + n + ":\n" + FailureExcerpt(testOutput(events, n)) + "\n")
		}
	}

	return strings.TrimRight(sb.String(), "\n"), complete
}

// failureAssertions is how many assertion lines cut off a test's tail a failureReport keeps.
const failureAssertions = 20

// FailureExcerpt is the last checkTailLines lines of a test's output after the first assertion lines before them.
func FailureExcerpt(out string) string {
	lines := strings.Split(out, "\n")
	cut := max(0, len(lines)-checkTailLines)
	early := assertions(lines[:cut])

	return strings.Join(append(early[:min(failureAssertions, len(early))], lines[cut:]...), "\n")
}

// failedEvents are the failed packages and their failed top-level tests in event order; built is false when one did
// not build.
func failedEvents(evs []testEvent) (pkgs []failedPkg, built bool) {
	built = true

	for _, e := range evs {
		if e.Action != actFail || strings.Contains(e.Test, "/") {
			continue
		}

		if e.FailedBuild != "" {
			built = false
		}

		k := slices.IndexFunc(pkgs, func(p failedPkg) bool { return p.pkg == e.Package })
		if k < 0 {
			pkgs, k = append(pkgs, failedPkg{pkg: e.Package}), len(pkgs)
		}

		if e.Test != "" {
			pkgs[k].tests = append(pkgs[k].tests, e.Test)
		}
	}

	return pkgs, built
}

// failedIn are the packages where test name failed.
func failedIn(evs []testEvent, name string) map[string]bool {
	failed := map[string]bool{}

	for _, e := range evs {
		if e.Test == name && e.Action == actFail {
			failed[e.Package] = true
		}
	}

	return failed
}

// isTestMarker says l is a line go test prints when a test starts, pauses or takes the output over.
func isTestMarker(l string) bool {
	l = strings.TrimSpace(l)

	return slices.ContainsFunc([]string{"=== RUN", "=== PAUSE", "=== CONT", "=== NAME"},
		func(m string) bool { return strings.HasPrefix(l, m) })
}

// packageOutput is the events' output grouped by package: ended packages first, in the order they ended.
func packageOutput(evs []testEvent) string {
	var (
		sb          strings.Builder
		ended, seen []string
		output      = map[string][]string{}
	)

	for _, e := range evs {
		switch {
		case e.Test == "" && e.ended():
			ended = append(ended, e.Package)
		case e.Action == actOutput:
			seen = append(seen, e.Package)
			output[e.Package] = append(output[e.Package], e.Output)
		}
	}

	for _, p := range slices.Concat(ended, seen) {
		sb.WriteString(strings.Join(output[p], ""))
		delete(output, p)
	}

	return sb.String()
}

// jsonText rebuilds go test's text from the events' output, grouped by package, so what reads that text reads the
// events; a package that failed to build gets its `FAIL PKG [build failed]` line at the end when the output lacks it.
func jsonText(events []byte) string {
	var sb strings.Builder

	evs := parseEvents(events)
	built := map[string]bool{}

	sb.WriteString(packageOutput(evs))

	for _, e := range evs {
		if e.Action == actOutput && (strings.Contains(e.Output, "[build failed]") || strings.Contains(e.Output, "[setup failed]")) {
			built[e.Package] = true
		}
	}

	for _, e := range evs {
		if e.Test == "" && e.Action == actFail && e.FailedBuild != "" && !built[e.Package] {
			sb.WriteString("FAIL\t" + e.Package + " [build failed]\n")
		}
	}

	return sb.String()
}

// unfinishedPackages are the sorted packages that started in events and ended with no pass, fail or skip result.
func unfinishedPackages(events []byte) []string {
	started, done := map[string]bool{}, map[string]bool{}

	for _, e := range parseEvents(events) {
		if e.Package == "" || e.Test != "" {
			continue
		}

		switch e.Action {
		case actStart:
			started[e.Package] = true
		case actPass, actFail, actSkip:
			done[e.Package] = true
		}
	}

	var out []string

	for p := range started {
		if !done[p] {
			out = append(out, p)
		}
	}

	slices.Sort(out)

	return out
}
