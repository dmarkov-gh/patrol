package tracker

import (
	"bytes"
	"go/ast"
	"go/build"
	"go/build/constraint"
	"go/parser"
	"go/scanner"
	"go/token"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	ReviewNone   = "none"
	ReviewSonnet = "sonnet"
	ReviewOpus   = "opus"

	DesignNone   = "none"
	DesignCheck  = "check"
	DesignMockup = "mockup"

	LandAuto = "auto"
	LandTap  = "tap"

	ShipAuto = "auto"
	ShipTap  = "tap"

	LevelReview  = "review"
	LevelComment = "comment"
	LevelApprove = "approve"

	roundsS = 1
	roundsM = 2
	roundsL = 3

	workflowsDir = ".github/workflows/"

	claudeMD    = "CLAUDE.md"
	WorkerBrief = ".claude/worker/brief.md" // a part coder's brief, read at each code step, not loaded by a session
)

// Shape is how far an item's flow runs: the lead's staffing over floors its kind, size and files set.
type Shape struct {
	Plan      bool    `json:"plan"`
	Architect string  `json:"architect,omitempty"`
	Coder     string  `json:"coder,omitempty"`
	Review    string  `json:"review"`
	Effort    Efforts `json:"effort,omitzero"` // empty: the agent's configured effort
	Rounds    int     `json:"rounds"`          // review rounds with blockers before the steward
	Design    string  `json:"design"`
	Land      string  `json:"land"` // tap: the change holds protected files and lands on the user's tap
	// Reload is the lead's call that the change needs patrol reloaded at once, so the user lands it.
	Reload bool `json:"reload,omitempty"`

	MockupOnly bool `json:"mockup_only,omitempty"` // the approved mockup settles the issue: no code, checks, review or design

	Pull bool `json:"pull,omitempty"` // an issue's: it lands a pull request, so patrol and not a coder runs its code step

	Ship       string `json:"ship,omitempty"` // a part's: tap waits for the user's Ship
	TeamReview bool   `json:"team_review,omitempty"`
	Make       bool   `json:"make,omitempty"`
	Rollout    bool   `json:"rollout,omitempty"`
	Test       bool   `json:"test,omitempty"`  // a part's: the test step runs after review
	Level      string `json:"level,omitempty"` // a review's: what patrol does with its findings
}

type Efforts struct {
	Architect string `json:"architect,omitempty"`
	Coder     string `json:"coder,omitempty"`
	Reviewer  string `json:"reviewer,omitempty"`
}

// Staffing is what the lead asks of the flow; a field left empty takes the default its size gives.
type Staffing struct {
	Plan      *bool    `json:"plan,omitempty"`
	Architect string   `json:"architect,omitempty"`
	Coder     string   `json:"coder,omitempty"`
	Review    string   `json:"review,omitempty"`
	Effort    Efforts  `json:"effort,omitzero"`
	Rounds    int      `json:"rounds,omitempty"`
	Design    string   `json:"design,omitempty"`
	Experts   []string `json:"experts,omitempty"` // the agents the steps should ask on their topic
	Reload    bool     `json:"reload,omitempty"`
}

// Tier is the model and effort the shape gives a role's step; a zero Tier takes the agent's configured one.
func (s *Shape) Tier(role string) Tier {
	switch role {
	case RoleArchitect:
		return Tier{Model: s.Architect, Effort: s.Effort.Architect}
	case RoleCoder:
		return Tier{Model: s.Coder, Effort: s.Effort.Coder}
	case RoleReviewer:
		if s.Level == LevelApprove {
			return Tier{Model: ReviewOpus, Effort: s.Effort.Reviewer}
		}

		if s.Review == ReviewNone {
			return Tier{}
		}

		return Tier{Model: s.Review, Effort: s.Effort.Reviewer}
	}

	return Tier{}
}

var designRank = rank(DesignNone, DesignCheck, DesignMockup) //nolint:gochecknoglobals // read-only order

func rank(levels ...string) map[string]int {
	out := make(map[string]int, len(levels))
	for i, l := range levels {
		out[l] = i
	}

	return out
}

func higher(rank map[string]int, a, b string) string {
	if _, ok := rank[b]; ok && rank[b] > rank[a] {
		return b
	}

	return a
}

func isUI(p string) bool { return strings.HasPrefix(p, "ui/") }

var testName = regexp.MustCompile(`(^|[-.])test(s|ing)?([-.]|$)`)

// DesignPath tells a file whose change the page may show: ui/index.html and a .ts, .tsx or .css file under ui/src but
// the tygo output and test files and helpers, which a basename word test, tests or testing marks.
func DesignPath(p string) bool {
	if p == "ui/index.html" {
		return true
	}

	if !strings.HasPrefix(p, "ui/src/") || strings.HasPrefix(p, "ui/src/api/") || testName.MatchString(path.Base(p)) {
		return false
	}

	switch path.Ext(p) {
	case ".ts", ".tsx", ".css":
		return true
	}

	return false
}

// Protected tells a path agents may only propose: a session started in the worktree would load it. It ignores letter
// case, as the file system may, and reads a name git quoted.
func Protected(p string) bool { return gitNamed(p, protectedName) }

// gitNamed matches p as written or, when git quoted it, unquoted.
func gitNamed(p string, match func(string) bool) bool {
	if strings.HasPrefix(p, `"`) {
		if name, err := strconv.Unquote(p); err == nil && match(name) {
			return true
		}
	}

	return match(p)
}

func protectedName(p string) bool {
	if strings.EqualFold(p, WorkerBrief) {
		return false
	}

	top, _, _ := strings.Cut(p, "/")

	return strings.EqualFold(path.Base(p), claudeMD) || strings.EqualFold(top, ".claude") || strings.EqualFold(top, "local")
}

// Automation tells a file that CI, a git or tool hook, or an MCP client runs. It reads names as Protected does.
func Automation(p string) bool { return gitNamed(p, automationName) }

func automationName(p string) bool {
	if slices.ContainsFunc([]string{workflowsDir, ".github/actions/", ".gitlab/ci/"}, func(prefix string) bool {
		return hasPrefixFold(p, prefix)
	}) {
		return true
	}

	dirs := strings.Split(p, "/")
	base := dirs[len(dirs)-1]

	if slices.ContainsFunc(dirs[:len(dirs)-1], func(dir string) bool {
		return strings.EqualFold(dir, ".githooks") || strings.EqualFold(dir, ".husky")
	}) {
		return true
	}

	if ext := path.Ext(base); hasPrefixFold(base, ".gitlab-ci") && (strings.EqualFold(ext, ".yml") || strings.EqualFold(ext, ".yaml")) {
		return true
	}

	return slices.ContainsFunc([]string{
		".mcp.json", ".pre-commit-config.yaml", "lefthook.yml", "lefthook.yaml", "lefthook-local.yml", ".lefthook.yml",
	}, func(name string) bool { return strings.EqualFold(base, name) })
}

func hasPrefixFold(s, prefix string) bool {
	runes, n := []rune(s), len([]rune(prefix))

	return len(runes) >= n && strings.EqualFold(string(runes[:n]), prefix)
}

const (
	agentRows     = "app/internal/agents/agents.yml"
	cliDir        = "app/internal/cli/"
	rolesDir      = "app/internal/roles/"
	grantsGolden  = "app/internal/roles/testdata/resolved.golden.json"
	exampleClaude = "local.example/claude/"
	exampleRules  = "local.example/claude/settings.json"
)

// userDirs are the dirs whose every file is a user path.
func userDirs() []string {
	return []string{
		// The deputy, and who approves.
		"app/internal/deputy/", "app/internal/proposal/",
		// The rights of a launch.
		"app/internal/gate/", "app/internal/sandboxset/", rolesDir, "app/internal/workerset/", "app/internal/claude/", ".claude/hooks/",
		// The user told from a session.
		"app/internal/remote/",
		// The SQL bound of `patrol db`.
		"app/internal/db/",
	}
}

// userFiles are the single user paths.
func userFiles() []string {
	return []string{
		// The deputy, and who approves.
		"app/internal/issueflow/deputy.go", "app/internal/tracker/deputy.go", "app/internal/tracker/approval.go",
		"app/internal/tracker/talk.go", "app/internal/tracker/shape.go", "app/internal/tracker/control.go",
		"app/internal/issueflow/approval.go", "app/internal/issueflow/phoneland.go", "app/internal/issueflow/gatereplay.go",
		"app/internal/patrol/gatereplay.go", "app/internal/flow/tap.go", "app/internal/flow/decide.go", "app/internal/issueflow/judge.go",
		"app/internal/flow/phoneland.go", "app/internal/flow/issue.go", "app/internal/flow/pull.go",
		".claude/agents/deputy.md", ".claude/agents/guard.md", ".claude/agents/sage.md", ".claude/agents/steward.md",
		// The settings an agent may recommend, and how one is written.
		"app/internal/config/allow.go", "app/internal/config/set.go",
		// The rights of a launch.
		agentRows, "app/internal/session/agentflag.go", "app/internal/session/agents.go", "app/internal/session/audit.go",
		"app/internal/session/browser.go", "app/internal/session/headless.go", "app/internal/session/instructions.go",
		"app/internal/session/kind.go", "app/internal/session/launches.go", "app/internal/session/models.go",
		"app/internal/session/profile.go", "app/internal/session/profiles.go", "app/internal/session/resolve.go",
		"app/internal/session/testdata/profiles.golden.json", "app/internal/engine/launch.go", "app/internal/engine/checkout.go",
		"app/internal/arearun/start.go", "app/internal/arearun/settle.go", "app/internal/patrol/stepsettings.go",
		"app/internal/patrol/ask.go", "app/internal/patrol/deputy_run.go",
		"app/internal/release/rollout.go", "app/internal/tasks/commands.go", "app/internal/issueflow/pull.go", ".claude/worker/settings.json",
		// Who the user is, who an answer is from and what a land holds.
		"app/internal/web/cookie.go", "app/internal/web/passkey.go", "app/internal/bus/delivery.go",
		"app/internal/area/ask.go", "app/internal/issueflow/lane.go", "app/internal/engine/diff.go",
		"app/internal/patrol/landfiles.go", "app/internal/patrol/answers.go", "app/internal/web/answers.go",
		"local/claude/worker.json", "local/claude/mcp.json", "config.yml",
		// The user told from a session.
		cliDir + "item.go", cliDir + "proposal.go", cliDir + "cli.go", cliDir + "hook.go",
		cliDir + "agent.go", cliDir + "area.go", cliDir + "config.go", cliDir + "feature.go",
		cliDir + "instruction.go", cliDir + "intake.go", cliDir + "issuectl.go", cliDir + "issue.go", cliDir + "kind.go",
		cliDir + "part.go", cliDir + "power.go", cliDir + "review.go", cliDir + "session.go", cliDir + "sys.go",
		cliDir + "task.go", cliDir + "userterm.go", cliDir + "term_darwin.go", cliDir + "term_other.go",
		"app/internal/patrol/inbox.go", "app/internal/web/routes.go", "app/internal/web/remote.go",
		// The tests that pin the rest.
		"app/features/issues/who_internal_test.go", "app/features/issues/main_internal_test.go",
		"app/internal/patrol/deputy_level_internal_test.go", "app/internal/patrol/stepsettings_internal_test.go",
		"app/internal/patrol/main_internal_test.go", "app/internal/rightpins/rights_internal_test.go",
		"app/internal/rightpins/main_internal_test.go", "app/internal/session/rights_internal_test.go",
		"app/internal/session/main_internal_test.go",
	}
}

// UserPath tells a path whose every change is the user's own to approve: who approves, what a launch may do and how the
// user is told from a session. It reads names as Protected does.
func UserPath(p string) bool { return gitNamed(p, userPathName) }

func userPathName(p string) bool {
	if slices.ContainsFunc(userDirs(), func(dir string) bool { return hasPrefixFold(p, dir) }) ||
		slices.ContainsFunc(userFiles(), func(file string) bool { return strings.EqualFold(p, file) }) {
		return true
	}

	if hasPrefixFold(p, exampleClaude) && !strings.EqualFold(p, exampleRules) {
		return true
	}

	dirs := strings.Split(p, "/")

	return strings.EqualFold(dirs[len(dirs)-1], ".mcp.json") || slices.ContainsFunc(dirs[1:], func(dir string) bool {
		return strings.EqualFold(dir, ".claude") || strings.EqualFold(dir, ".claude-plugin")
	})
}

// RunsTests tells a path that decides which tests a change's checks run: make takes a GNUmakefile before the Makefile,
// and tools/go.mod names the test runner. It reads names as Protected does.
func RunsTests(p string) bool {
	return gitNamed(p, func(p string) bool {
		return strings.EqualFold(p, "Makefile") || strings.EqualFold(p, "GNUmakefile") ||
			slices.ContainsFunc([]string{"tools/", "app/internal/repotest/", "app/internal/issueflow/checks/"}, func(dir string) bool {
				return hasPrefixFold(p, dir)
			})
	})
}

// Risky tells a path of the policy itself: its change needs the stronger reviewer and lands on the user's tap. It
// ignores letter case, as the file system may.
func Risky(p string) bool {
	if UserPath(p) || RunsTests(p) {
		return true
	}

	for _, prefix := range []string{"app/internal/store/", ".claude/worker/", "scripts/", ".claude/settings", workflowsDir} {
		if hasPrefixFold(p, prefix) {
			return true
		}
	}

	// Past CLAUDE.md, the files that decide the review floor and the plan check.
	return slices.ContainsFunc([]string{
		claudeMD, "app/internal/tracker/scope.go", "app/internal/contract/plan.go", "app/internal/engine/outside.go", exampleRules,
	}, func(file string) bool { return strings.EqualFold(p, file) })
}

// RiskyOf are the Risky paths of a change; the golden of the grants beside no source or non-test .go file is none.
func RiskyOf(changed []string) []string {
	goCode := func(p string) bool { return strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") }
	regenerated := !slices.ContainsFunc(changed, func(p string) bool { return source(p) || gitNamed(p, goCode) })
	golden := func(p string) bool { return strings.EqualFold(p, grantsGolden) }

	return slices.DeleteFunc(slices.Clone(changed), func(p string) bool {
		return !Risky(p) || regenerated && gitNamed(p, golden)
	})
}

// PinTest says p is a test file of a package whose tests hold what the paths do not. It ignores letter case.
func PinTest(p string) bool {
	const suffix = "_test.go"

	dir, name := path.Split(p)

	return len(name) >= len(suffix) && strings.EqualFold(name[len(name)-len(suffix):], suffix) &&
		slices.ContainsFunc([]string{"app/features/issues/", "app/internal/patrol/", "app/internal/session/"},
			func(pin string) bool { return strings.EqualFold(dir, pin) })
}

// StopPath says a change of p can stop the pin tests: a PinTest, or a non-test Go file of app/ outside app/cmd/, which
// a pin package may import. It ignores letter case.
func StopPath(p string) bool {
	return PinTest(p) || hasPrefixFold(p, "app/") && !hasPrefixFold(p, "app/cmd/") &&
		strings.EqualFold(path.Ext(p), ".go") && !isGoTest(p)
}

func isGoTest(p string) bool {
	const suffix = "_test.go"

	return len(p) >= len(suffix) && strings.EqualFold(p[len(p)-len(suffix):], suffix)
}

const (
	pkgOS    = "os"
	exitStop = `\b(os|syscall)\s*\.\s*Exit\b|\.\s*Exit\s*\(|\bflag\s*\.\s*(Set|Lookup|CommandLine)\b|\bos\s*\.\s*Args\b`
	procStop = exitStop + `|\.\s*Goexit\b|\b(syscall|unix)\s*\.\s*Exec\b`
)

var (
	// testStop matches what ends or skips tests other than its own, under any import name of the receiver.
	testStop = regexp.MustCompile(`\bfunc\s+TestMain\b|\.\s*(Goexit|Skip|Skipf|SkipNow)\b|` + exitStop)
	// binStop and skipStop are the stops of a non-test file, without and with an import of testing.
	binStop  = regexp.MustCompile(procStop)
	skipStop = regexp.MustCompile(procStop + `|\.\s*(Skip|Skipf|SkipNow)\b`)
)

// goSrc is one side of a changed Go file: code is its source with the comments blanked, tags the build constraint lines.
type goSrc struct {
	code   []byte
	tags   []string
	file   *ast.File // nil for a side that does not exist
	broken bool
}

func parseGo(src []byte) goSrc {
	if src == nil {
		return goSrc{}
	}

	file, err := parser.ParseFile(token.NewFileSet(), "", src, 0)
	s := goSrc{file: file, broken: err != nil}
	s.code, s.tags = uncomment(src)

	return s
}

func uncomment(src []byte) (code []byte, tags []string) {
	var scan scanner.Scanner

	fset := token.NewFileSet()
	f := fset.AddFile("", fset.Base(), len(src))
	scan.Init(f, src, nil, scanner.ScanComments)
	code = slices.Clone(src)
	header := true

	for {
		pos, tok, lit := scan.Scan()

		if tok == token.EOF {
			return code, tags
		}

		header = header && tok != token.PACKAGE

		if tok != token.COMMENT {
			continue
		}

		if header && (constraint.IsGoBuild(lit) || constraint.IsPlusBuild(lit)) {
			tags = append(tags, strings.TrimSpace(lit))
		}

		from := f.Offset(pos)
		blank(code[from : from+commentLen(src[from:])])
	}
}

// commentLen is the length of the comment src starts with: the scanner's literal drops carriage returns.
func commentLen(src []byte) int {
	end, keep := "\n", 0
	if bytes.HasPrefix(src, []byte("/*")) {
		end, keep = "*/", len("*/")
	}

	if k := bytes.Index(src[len("//"):], []byte(end)); k >= 0 {
		return len("//") + k + keep
	}

	return len(src)
}

func blank(b []byte) {
	for i := range b {
		b[i] = ' '
	}
}

func squash(b []byte) string { return strings.Join(strings.Fields(string(b)), " ") }

func (s *goSrc) offset(p token.Pos) int { return int(p - s.file.FileStart) }

func (s *goSrc) text(n ast.Node) []byte { return s.code[s.offset(n.Pos()):s.offset(n.End())] }

func (s *goSrc) imports(name string) bool {
	return s.file != nil && slices.ContainsFunc(s.file.Imports, func(i *ast.ImportSpec) bool {
		return i.Path.Value == strconv.Quote(name)
	})
}

// aliases are the imports of os, syscall and flag under another name or a dot, which hide a stop from the patterns.
func (s *goSrc) aliases() (out []string) {
	if s.file == nil {
		return nil
	}

	for _, i := range s.file.Imports {
		p, err := strconv.Unquote(i.Path.Value)
		if err != nil || i.Name == nil || i.Name.Name == "_" || i.Name.Name == p {
			continue
		}

		if slices.Contains([]string{pkgOS, "syscall", "flag"}, p) {
			out = append(out, "import "+i.Name.Name+" "+i.Path.Value)
		}
	}

	return out
}

// plainArgs are the reads os.Args[0] and os.Args[1:] under d that nothing writes through.
func plainArgs(d ast.Node) []*ast.SelectorExpr {
	var reads []*ast.SelectorExpr

	written := map[ast.Expr]bool{}

	ast.Inspect(d, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			for _, e := range x.Lhs {
				written[operand(e)] = true
			}
		case *ast.IncDecStmt:
			written[operand(x.X)] = true
		case *ast.RangeStmt:
			written[operand(x.Key)] = true
			written[operand(x.Value)] = true
		case *ast.UnaryExpr:
			if x.Op == token.AND {
				written[operand(x.X)] = true
			}
		case *ast.IndexExpr:
			if sel := argsOf(x.X); sel != nil && isLit(x.Index, "0") {
				reads = append(reads, sel)
			}
		case *ast.SliceExpr:
			if sel := argsOf(x.X); sel != nil && isLit(x.Low, "1") && x.High == nil {
				reads = append(reads, sel)
			}
		}

		return true
	})

	return slices.DeleteFunc(reads, func(sel *ast.SelectorExpr) bool { return written[sel] })
}

// operand is what a write to e changes.
func operand(e ast.Expr) ast.Expr {
	switch x := e.(type) {
	case *ast.IndexExpr:
		return operand(x.X)
	case *ast.SliceExpr:
		return operand(x.X)
	case *ast.ParenExpr:
		return operand(x.X)
	}

	return e
}

// argsOf is e when it is os.Args, else nil.
func argsOf(e ast.Expr) *ast.SelectorExpr {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Args" {
		return nil
	}

	if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != pkgOS {
		return nil
	}

	return sel
}

func isLit(e ast.Expr, value string) bool {
	lit, ok := e.(*ast.BasicLit)

	return ok && lit.Value == value
}

// match is the stop of the declaration d, "" when it holds none.
func (s *goSrc) match(d ast.Decl, stop *regexp.Regexp) string {
	masked := goSrc{code: slices.Clone(s.code), file: s.file}
	for _, sel := range plainArgs(d) {
		blank(masked.text(sel))
	}

	return stop.FindString(squash(masked.text(d)))
}

type stopDecl struct{ text, mark string }

func byText(a, b stopDecl) int { return strings.Compare(a.text, b.text) }

// stops are the declarations of the side that hold a stop, sorted by text; unparsed is the stop of a side that does not
// parse.
func (s *goSrc) stops(stop *regexp.Regexp) (decls []stopDecl, unparsed string) {
	switch {
	case s.broken:
		return nil, stop.FindString(squash(s.code))
	case s.file == nil:
		return nil, ""
	}

	for _, d := range s.file.Decls {
		if mark := s.match(d, stop); mark != "" {
			decls = append(decls, stopDecl{squash(s.text(d)), mark})
		}
	}

	slices.SortFunc(decls, byText)

	return decls, ""
}

// built says Go takes a file of the name on some system: a GOOS or GOARCH suffix and a leading _ or . leave it out.
func built(name string) bool {
	const nowhere = "nowhere"

	ctx := build.Context{GOOS: nowhere, GOARCH: nowhere, Compiler: "gc", OpenFile: func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("package p\n")), nil
	}}
	ok, err := ctx.MatchFile(".", name)

	return ok && err == nil
}

// StopChanged is what the change of p does to the stopping of tests, "" for nothing; a nil side has no declarations.
// A test file also counts for a changed build constraint and an added name Go leaves out.
func StopChanged(p string, before, after []byte) string {
	was, now := parseGo(before), parseGo(after)
	test := isGoTest(p)

	switch {
	case !test || after == nil:
	case !slices.Equal(was.tags, now.tags):
		return "//go:build"
	case before == nil && !built(path.Base(p)):
		return path.Base(p)
	}

	had := was.aliases()
	for _, a := range now.aliases() {
		if !slices.Contains(had, a) {
			return a
		}
	}

	switch {
	case test:
		return declStop(&was, &now, testStop)
	case was.imports("testing") || now.imports("testing"):
		return declStop(&was, &now, skipStop)
	}

	return declStop(&was, &now, binStop)
}

// declStop is a stop of one side's declarations that the other side lacks; an unparsed side gives its own.
func declStop(was, now *goSrc, stop *regexp.Regexp) string {
	old, mark := was.stops(stop)
	if mark != "" {
		return mark
	}

	cur, mark := now.stops(stop)
	if mark != "" {
		return mark
	}

	k := 0
	for k < len(old) && k < len(cur) && old[k].text == cur[k].text {
		k++
	}

	// The lists are sorted, so the lesser of the two first unequal ones is in one list only.
	rest := slices.Concat(old[k:min(k+1, len(old))], cur[k:min(k+1, len(cur))])
	if len(rest) == 0 {
		return ""
	}

	return slices.MinFunc(rest, byText).mark
}

// refsIn are the names n takes from its package or calls as a method: a local of the same name is none.
func refsIn(n ast.Node, self *ast.Ident) (out []string) {
	ast.Inspect(n, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id != self && (id.Obj == nil || id.Obj.Kind == ast.Fun) {
			out = append(out, id.Name)
		}

		return true
	})

	return out
}

// StopFuncs are the names of the funcs and methods of the package's test files that hold a stop or reference one that
// does, through any number of others.
func StopFuncs(files [][]byte) []string {
	refs := map[string][]string{}
	stops := map[string]bool{}

	for _, src := range files {
		s := parseGo(src)
		if s.file == nil || s.broken {
			continue
		}

		for _, d := range s.file.Decls {
			f, ok := d.(*ast.FuncDecl)
			if !ok || f.Name.Name == "init" || f.Name.Name == "_" {
				continue
			}

			refs[f.Name.Name] = append(refs[f.Name.Name], refsIn(f, f.Name)...)
			stops[f.Name.Name] = stops[f.Name.Name] || s.match(f, testStop) != ""
		}
	}

	for grew := true; grew; {
		grew = false

		for name, used := range refs {
			if !stops[name] && slices.ContainsFunc(used, func(u string) bool { return stops[u] }) {
				stops[name], grew = true, true
			}
		}
	}

	var out []string

	for name, stop := range stops {
		if stop {
			out = append(out, name)
		}
	}

	slices.Sort(out)

	return out
}

// declRefs are the references of each top-level declaration of src by its name.
func declRefs(src []byte) map[string][]string {
	out := map[string][]string{}

	s := parseGo(src)
	if s.file == nil {
		return out
	}

	for _, d := range s.file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			key := d.Name.Name
			if d.Recv != nil && len(d.Recv.List) > 0 {
				key = string(s.text(d.Recv.List[0].Type)) + "." + key
			}

			out[key] = append(out[key], refsIn(d, d.Name)...)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch spec := spec.(type) {
				case *ast.ValueSpec:
					key := spec.Names[0].Name
					out[key] = append(out[key], refsIn(spec, nil)...)
				case *ast.TypeSpec:
					out[spec.Name.Name] = append(out[spec.Name.Name], refsIn(spec, spec.Name)...)
				}
			}
		}
	}

	return out
}

// StopRef is a name of funcs that a declaration present on both sides references only after the change, "" for none.
func StopRef(before, after []byte, funcs []string) string {
	was := declRefs(before)

	var found []string

	for key, used := range declRefs(after) {
		had, ok := was[key]
		if !ok {
			continue
		}

		for _, name := range used {
			if slices.Contains(funcs, name) && !slices.Contains(had, name) {
				found = append(found, name)
			}
		}
	}

	if len(found) == 0 {
		return ""
	}

	return slices.Min(found)
}

// MaxExtraFiles is the most files outside the plan patrol allows by itself.
const MaxExtraFiles = 3

// Extendable tells a clean repo-relative path patrol may add to a change by itself: neither protected nor risky.
func Extendable(p string) bool {
	clean := p != "" && p != "." && !strings.HasPrefix(p, "/") && path.Clean(p) == p && !strings.HasPrefix(p, "../")

	return clean && !Protected(p) && !Risky(p)
}

// ReloadPaths are what a reload rebuilds or reinstalls: the binary, the page and the sidebar.
func ReloadPaths() []string { return []string{"app", "ui", "cmux"} }

// NeedsReload tells a path a reload rebuilds: one of ReloadPaths or a file under one.
func NeedsReload(p string) bool {
	return slices.ContainsFunc(ReloadPaths(), func(r string) bool { return p == r || strings.HasPrefix(p, r+"/") })
}

func prose(p string) bool {
	return strings.HasSuffix(p, ".md") && !strings.HasPrefix(p, ".claude/worker/")
}

// DeriveShape is the flow staff asks for within bounds, never below the floors: the strong reviewer for security, protected
// and policy files even over the ceiling, a review of any code, a design check of the page, the user's tap for protected and
// risky files.
func DeriveShape(kind Category, size string, files []string, uiMajor bool, staff *Staffing, bounds Bounds) Shape {
	if staff == nil {
		staff = &Staffing{}
	}

	strong := ReviewSonnet
	if size == SizeL {
		strong = ReviewOpus
	}

	sh := Shape{Plan: planOf(size, files, staff.Plan), Architect: bounds.model(RoleArchitect, strong, staff.Architect),
		Coder: bounds.model(RoleCoder, strong, staff.Coder), Design: DesignNone, Land: LandAuto,
		Effort: Efforts{Architect: bounds.effort(RoleArchitect, staff.Effort.Architect),
			Coder: bounds.effort(RoleCoder, staff.Effort.Coder)}}

	sh.Review = reviewer(kind, size, files, staff.Review, bounds)
	if sh.Review != ReviewNone {
		sh.Effort.Reviewer = bounds.effort(RoleReviewer, staff.Effort.Reviewer)
	}

	sh.Rounds = roundsOf(size, staff.Rounds, sh.Review)

	switch {
	case uiMajor:
		sh.Design = DesignMockup
	case slices.ContainsFunc(files, DesignPath):
		sh.Design = DesignCheck
	}

	sh.Design = higher(designRank, sh.Design, staff.Design)

	if slices.ContainsFunc(files, Protected) || slices.ContainsFunc(files, Risky) || staff.Reload {
		sh.Land = LandTap
	}

	sh.Reload = staff.Reload

	return sh
}

// mockupOnlyShape is sh cut to an issue whose approved mockup is the whole result.
func mockupOnlyShape(sh Shape) Shape { //nolint:gocritic // copy is intended: sh is the derived shape the result edits
	sh.MockupOnly = true
	sh.Plan = false
	sh.Review = ReviewNone
	sh.Rounds = 0
	sh.Effort.Reviewer = ""
	sh.Design = DesignMockup
	sh.Land = LandAuto
	sh.Reload = false

	return sh
}

// RaiseReview is sh with the review its changed files need when it has none.
func RaiseReview(sh *Shape, category Category, size string, changed []string) Shape {
	out := *sh
	if out.Review != ReviewNone || out.MockupOnly || len(changed) == 0 {
		return out
	}

	if floor := reviewFloor(category, changed); floor != ReviewNone {
		out.Review, out.Rounds = floor, roundsOf(size, 0, floor)
	}

	return out
}

// reviewer is the review asked, else the size's, within the reviewer's bound and never below the files' floor.
func reviewer(kind Category, size string, files []string, asked string, bounds Bounds) string {
	r := reviewOf(kind, size, files)
	if _, ok := modelRank[asked]; ok || asked == ReviewNone {
		r = asked
	}

	floor := reviewFloor(kind, files)

	r = atLeast(r, floor)
	if r == ReviewNone {
		return r
	}

	return atLeast(bounds.model(RoleReviewer, r, ""), floor)
}

func atLeast(r, floor string) string {
	switch {
	case floor == ReviewNone:
		return r
	case r == ReviewNone || modelRank[r] < modelRank[floor]:
		return floor
	}

	return r
}

func roundsOf(size string, asked int, review string) int {
	switch {
	case review == ReviewNone:
		return 0
	case asked >= roundsS && asked <= roundsL:
		return asked
	case size == SizeS:
		return roundsS
	case size == SizeM:
		return roundsM
	}

	return roundsL
}

const planFiles = 4

// planOf is the asked plan, else one for L, and always one the files' floor needs.
func planOf(size string, files []string, asked *bool) bool {
	if asked != nil {
		return *asked || planFloor(files)
	}

	return size == SizeL || planFloor(files)
}

// planFloor: a change across many source files, or source in app/ and ui/, gets a plan whatever the lead asks.
func planFloor(files []string) bool {
	files = slices.DeleteFunc(slices.Clone(files), func(p string) bool { return !source(p) })
	app := slices.ContainsFunc(files, func(p string) bool { return strings.HasPrefix(p, "app/") })

	return len(files) >= planFiles || app && slices.ContainsFunc(files, isUI)
}

// source tells a file that is not a test, not under testdata/ and not prose.
func source(p string) bool {
	test := slices.ContainsFunc([]string{"_test.go", ".test.ts", ".test.tsx"},
		func(s string) bool { return strings.HasSuffix(p, s) })

	return !test && !strings.Contains("/"+p, "/testdata/") && !prose(p)
}

// reviewFloor is the least review the files take, whatever the lead asks.
func reviewFloor(kind Category, files []string) string {
	switch {
	case kind == CategorySecurity || slices.ContainsFunc(files, Risky) ||
		slices.ContainsFunc(files, func(p string) bool { return Protected(p) && !prose(p) }):
		return ReviewOpus
	case slices.ContainsFunc(files, func(p string) bool { return !prose(p) }):
		return ReviewSonnet
	}

	return ReviewNone
}

func reviewOf(kind Category, size string, files []string) string {
	switch {
	case kind == CategorySecurity || slices.ContainsFunc(files, Risky):
		return ReviewOpus
	case len(files) > 0 && !slices.ContainsFunc(files, func(p string) bool { return !prose(p) }):
		return ReviewNone
	case size == SizeL:
		return ReviewOpus
	}

	return ReviewSonnet
}

// DerivePartShape is a part's flow from its spec: a plan unless S, a review of at least sonnet and opus for L, rounds
// by size, a team review unless the spec turns it off, a test step when the spec lists test checks; Make and
// Rollout are on until the runner finds the repo has no tasks.make.after_review target or deploys nothing.
func DerivePartShape(spec *PartSpec, shipAuto bool, bounds Bounds) Shape {
	architect, review := ReviewSonnet, ReviewSonnet
	if spec.Size == SizeL {
		architect, review = ReviewOpus, ReviewOpus
	}

	sh := Shape{Plan: spec.Size != SizeS, Architect: bounds.model(RoleArchitect, architect, ""),
		Coder: bounds.model(RoleCoder, ReviewSonnet, ""), Review: atLeast(bounds.model(RoleReviewer, review, ""), ReviewSonnet),
		Design: DesignNone, Ship: ShipTap, TeamReview: spec.TeamReview == nil || *spec.TeamReview, Make: true, Rollout: true,
		Test: len(spec.Test) > 0,
		Effort: Efforts{Architect: bounds.effort(RoleArchitect, ""), Coder: bounds.effort(RoleCoder, ""),
			Reviewer: bounds.effort(RoleReviewer, "")}}

	sh.Rounds = roundsOf(spec.Size, 0, sh.Review)

	if shipAuto {
		sh.Ship = ShipAuto
	}

	return sh
}

// PartReviewer is the reviewer a part's diff takes: opus once it touches a protected or an automation file.
func PartReviewer(sh *Shape, changed []string) Tier {
	t := sh.Tier(RoleReviewer)
	if slices.ContainsFunc(changed, Protected) || slices.ContainsFunc(changed, Automation) {
		t.Model = ReviewOpus
	}

	return t
}
