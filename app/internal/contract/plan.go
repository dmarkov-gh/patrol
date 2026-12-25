package contract

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"
)

var ErrPlan = errors.New("bad plan")

// Op is what a plan does to a file.
type Op string

const (
	OpNew    Op = "new"
	OpChange Op = "change"
	OpDelete Op = "delete"
	OpRename Op = "rename"
	OpFix    Op = "fix" // a fix round's file, naming the finding
)

func ops() []Op { return []Op{OpNew, OpChange, OpDelete, OpRename, OpFix} }

// Plan is how a change will be made, file by file; Options are set only on a plan left open for a choice.
type Plan struct {
	Cause      string   `json:"cause"` // path:line
	Files      []File   `json:"files"`
	Signatures []string `json:"signatures,omitempty"`
	Tests      []Test   `json:"tests,omitempty"`
	NoTests    string   `json:"no_tests,omitempty"` // why no test is planned
	NotDoing   []string `json:"not_doing,omitempty"`
	Options    []string `json:"options,omitempty"`

	DesignChecks []string `json:"design_checks,omitempty"` // page checks for the design step; not in Markdown
}

// File is one file a plan touches; To is a rename's target.
type File struct {
	Path   string `json:"path"`
	Op     Op     `json:"op"`
	To     string `json:"to,omitempty"`
	Change string `json:"change"`
	Serves string `json:"serves,omitempty"`
}

// Handoff is what a role passes to the next launch: what it read, what it decided, the state of the work and what is left.
type Handoff struct {
	Reads     []string `json:"reads,omitempty"` // path:line the work needs
	Decisions []string `json:"decisions,omitempty"`
	State     string   `json:"state,omitempty"`
	Left      []string `json:"left,omitempty"`
}

// Test is one planned test and the case it covers.
type Test struct {
	Name   string `json:"name"`
	Covers string `json:"covers"`
}

// UnmarshalJSON also reads a bare name, the shape of plans stored before tests had covers.
func (t *Test) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, &t.Name); err == nil {
		return nil
	}

	type plain Test

	if err := json.Unmarshal(b, (*plain)(t)); err != nil {
		return fmt.Errorf("plan test: %w", err)
	}

	return nil
}

// Check validates a plan and cleans its paths; an open plan needs only its options.
func (p *Plan) Check(open bool) error {
	switch {
	case open && len(p.Options) == 0:
		return fmt.Errorf("%w: an open plan names no option", ErrPlan)
	case open:
		return nil
	case len(p.Options) > 0:
		return fmt.Errorf("%w: options on a plan that is not open", ErrPlan)
	}

	return p.check()
}

// Paths are the files the plan touches, a rename's target included.
func (p *Plan) Paths() []string {
	var out []string

	for _, f := range p.Files {
		out = append(out, f.Path)
		if f.To != "" {
			out = append(out, f.To)
		}
	}

	return out
}

func (f *File) check() error {
	var err error

	if f.Path, err = cleanPath(f.Path); err != nil {
		return err
	}

	switch {
	case !slices.Contains(ops(), f.Op):
		return fmt.Errorf("%w: %s op %q", ErrPlan, f.Path, f.Op)
	case strings.TrimSpace(f.Change) == "":
		return fmt.Errorf("%w: %s says no change", ErrPlan, f.Path)
	case f.Op == OpRename && f.To == "":
		return fmt.Errorf("%w: rename of %s has no target", ErrPlan, f.Path)
	case f.Op != OpRename && f.To != "":
		return fmt.Errorf("%w: %s has a target but is no rename", ErrPlan, f.Path)
	case f.To != "":
		if f.To, err = cleanPath(f.To); err != nil {
			return err
		}
	}

	return refuseGlobs(f.Path, f.To)
}

func refuseGlobs(paths ...string) error {
	for _, p := range paths {
		if Glob(p) {
			return fmt.Errorf("%w: path %q is a glob: name each file", ErrPlan, p)
		}
	}

	return nil
}

var braceList = regexp.MustCompile(`\{[^{}]*,[^{}]*\}`)

// Glob says p is a pattern: it holds `*`, `?` or a brace list `{a,b}`.
func Glob(p string) bool { return strings.ContainsAny(p, "*?") || braceList.MatchString(p) }

// BreaksLine says s holds a control character or a Unicode line or paragraph separator.
func BreaksLine(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) })
}

// cleanPath keeps a dir's trailing slash: the dir is the planned path.
func cleanPath(p string) (string, error) {
	if BreaksLine(p) {
		return "", fmt.Errorf("%w: path %q holds a control character", ErrPlan, p)
	}

	p = strings.TrimSpace(p)

	c := path.Clean(p)
	if c == "." || path.IsAbs(c) || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("%w: path %q must be repo-relative", ErrPlan, p)
	}

	if strings.HasSuffix(p, "/") {
		c += "/"
	}

	return c, nil
}

const (
	headFiles      = "Files"
	headSignatures = "Signatures"
	headTests      = "Tests"
	headNotDoing   = "Not doing"
	headChoices    = "Choices"

	dash  = " — "
	arrow = " → "
	none  = "none"
)

// Markdown is the plan in the worker's plan form, with its cause.
func (p *Plan) Markdown() string {
	var b strings.Builder

	if p.Cause != "" {
		fmt.Fprintf(&b, "Cause: %s\n", p.Cause)
	}

	files := make([]string, 0, len(p.Files))
	for _, f := range p.Files {
		files = append(files, f.line())
	}

	tests := make([]string, 0, len(p.Tests)+1)
	for _, t := range p.Tests {
		tests = append(tests, strings.TrimSuffix(t.Name+dash+t.Covers, dash))
	}

	if p.NoTests != "" {
		tests = append(tests, none+dash+p.NoTests)
	}

	for _, s := range []struct {
		head  string
		items []string
	}{
		{headFiles, files}, {headSignatures, p.Signatures}, {headTests, tests}, {headNotDoing, p.NotDoing},
		{headChoices, p.Options},
	} {
		b.WriteString("## " + s.head + "\n")

		for _, it := range s.items {
			b.WriteString("- " + it + "\n")
		}
	}

	return b.String()
}

func (f *File) line() string {
	head := "`" + f.Path + "`"
	if f.To != "" {
		head += arrow + "`" + f.To + "`"
	}

	parts := []string{head, string(f.Op), f.Change}
	if f.Serves != "" {
		parts = append(parts, f.Serves)
	}

	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), dash)
}

func (p *Plan) check() error {
	switch {
	case strings.TrimSpace(p.Cause) == "":
		return fmt.Errorf("%w: no cause", ErrPlan)
	case len(p.Files) == 0:
		return fmt.Errorf("%w: no file", ErrPlan)
	case len(p.Tests) == 0 && strings.TrimSpace(p.NoTests) == "":
		return fmt.Errorf("%w: neither tests nor no_tests", ErrPlan)
	}

	for k := range p.Files {
		if err := p.Files[k].check(); err != nil {
			return err
		}
	}

	for _, t := range p.Tests {
		if strings.TrimSpace(t.Name) == "" {
			return fmt.Errorf("%w: a test has no name", ErrPlan)
		}
	}

	return nil
}

// Outside is a verified blocker for each changed file the plan does not name; a derived file never counts, and a
// planned directory covers only the files coverable allows.
func Outside(changed, planned []string, generated map[string][]string, coverable func(string) bool) []Finding {
	if len(planned) == 0 {
		return nil
	}

	var out []Finding

	for _, f := range changed {
		if !isPlanned(f, planned, coverable) && !derived(f, generated) {
			out = append(out, Finding{Check: CheckPlan, Severity: SeverityBlocker, Path: f, Confidence: maxConfidence,
				Verified: true, Text: "changes a file outside the plan", Fix: "revert it, or have the plan name it"})
		}
	}

	return out
}

// Named says a blocker of findings names the repo-relative file as its Path, or alone in backticks in its Fix,
// optionally with :line or :line-line.
func Named(findings []Finding, file string) bool {
	quoted := regexp.MustCompile("`" + regexp.QuoteMeta(file) + "(?::\\d+(?:-\\d+)?)?`")

	return slices.ContainsFunc(Only(findings, SeverityBlocker), func(f Finding) bool {
		return f.Path == file || quoted.MatchString(f.Fix)
	})
}

var stampPrefix = regexp.MustCompile(`^\d{8}_?\d{6}_`)

var plannedPrefix = regexp.MustCompile(`^(?:\d{8}_?\d{6}|YYYYMMDD_?HHMMSS|<[^>/]*>)_`)

// isPlanned tells a file the plan names, a coverable one under a directory it names, or one differing only in its
// timestamp, `YYYYMMDDHHMMSS_` or `<placeholder>_`.
func isPlanned(f string, paths []string, coverable func(string) bool) bool {
	under := func(p string) bool { return strings.HasPrefix(f, strings.TrimSuffix(p, "/")+"/") }
	if slices.Contains(paths, f) || slices.ContainsFunc(paths, under) && coverable(f) {
		return true
	}

	base := path.Base(f)
	if !stampPrefix.MatchString(base) {
		return false
	}

	rest := stampPrefix.ReplaceAllString(base, "")

	return slices.ContainsFunc(paths, func(p string) bool {
		pb := path.Base(p)

		return path.Dir(p) == path.Dir(f) && plannedPrefix.MatchString(pb) && plannedPrefix.ReplaceAllString(pb, "") == rest
	})
}

// derived tells a file no plan has to name: a generated file, a lock file, vendored code or a test.
func derived(f string, generated map[string][]string) bool {
	if _, ok := generated[f]; ok {
		return true
	}

	lockFiles := []string{"go.sum", "go.work.sum", "package-lock.json", "composer.lock", "yarn.lock", "pnpm-lock.yaml",
		"poetry.lock", "uv.lock"}

	return slices.Contains(lockFiles, path.Base(f)) || strings.HasPrefix(f, "vendor/") || isTest(f)
}

// isTest tells a test or its data by its directory or name.
func isTest(f string) bool {
	dirs, base := "/"+path.Dir(f)+"/", path.Base(f)

	return slices.ContainsFunc([]string{"/test/", "/tests/", "/__tests__/", "/testdata/"}, func(d string) bool {
		return strings.Contains(dirs, d)
	}) || slices.ContainsFunc([]string{"_test.go", "Test.php", "_test.py"}, func(s string) bool {
		return strings.HasSuffix(base, s)
	}) || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") ||
		strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py")
}

const (
	tygoConfig = "app/tygo.yaml"
	tygoModule = "patrol/"
	tygoAppDir = "app"
	needsJSON  = "ui/src/api/needs.json"
	needsGo    = "app/internal/featurelist/needs.go"
	manifestTS = "ui/src/api/manifest.ts"
	manifestGo = "app/internal/featurelist/manifest.go"
	kitMD      = "docs/ui/kit.md"
	catalogTS  = "ui/src/features/page/catalog.ts"
)

// Generated maps each file of `make ui-gen` and the kit doc test to its sources; empty without a readable app/tygo.yaml.
func Generated(fsys fs.FS) map[string][]string {
	data, err := fs.ReadFile(fsys, tygoConfig)
	if err != nil {
		return nil
	}

	var cfg struct {
		Packages []struct {
			Path         string   `yaml:"path"`
			OutputPath   string   `yaml:"output_path"`
			IncludeFiles []string `yaml:"include_files"`
		} `yaml:"packages"`
	}

	if yaml.Unmarshal(data, &cfg) != nil {
		return nil
	}

	out := map[string][]string{needsJSON: {needsGo}, manifestTS: {manifestGo}, kitMD: {catalogTS}}

	for _, p := range cfg.Packages {
		rel, ok := strings.CutPrefix(p.Path, tygoModule)
		if !ok || p.OutputPath == "" {
			continue
		}

		dir := path.Join(tygoAppDir, rel)
		gen := path.Join(tygoAppDir, p.OutputPath)

		names := p.IncludeFiles
		if len(names) == 0 {
			names = goFiles(fsys, dir)
		}

		for _, n := range names {
			out[gen] = append(out[gen], path.Join(dir, n))
		}
	}

	return out
}

func goFiles(fsys fs.FS, dir string) []string {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil
	}

	var names []string

	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
			names = append(names, n)
		}
	}

	return names
}
