package checks

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/flow"
	"patrol/internal/paths"
	"patrol/internal/touched"
)

// Cmd is one check: the argv to run and the exit codes besides 0 that pass.
type Cmd struct {
	Argv []string
	Pass []int
}

const (
	gitBin        = "git"
	diffWord      = "diff"
	diffCheckFlag = "--check"
	localPrefix   = paths.LocalDir + "/"
	flagPrefix    = "--prefix"
	argsEnd       = "--"
)

// inDir is `prog -C wt` with the arguments.
func inDir(prog, wt string, args ...string) Cmd {
	return Cmd{Argv: append([]string{prog, flagDir, wt}, args...)}
}

func makeCheck(wt string, args ...string) Cmd { return inDir(makeBin, wt, args...) }

// makeChecks are whole's parts run one by one, each timed and the first failure stopping the rest; a Makefile
// without them runs whole.
func makeChecks(wt, whole string, parts ...string) []Cmd {
	if len(flow.MakefileTargets(wt, parts)) < len(parts) {
		return []Cmd{makeCheck(wt, whole)}
	}

	out := make([]Cmd, len(parts))
	for k, p := range parts {
		out[k] = makeCheck(wt, p)
	}

	return out
}

// String is the command as a shell line, a word with a special character single-quoted.
func (c Cmd) String() string {
	words := make([]string, len(c.Argv))

	for k, a := range c.Argv {
		words[k] = a
		if a == "" || strings.ContainsFunc(a, func(r rune) bool { return !isPlainWordRune(r) }) {
			words[k] = shellQuote(a)
		}
	}

	return strings.Join(words, " ")
}

func isPlainWordRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_./=:@%+-", r)
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// flagDir is the flag git, make and go take for the dir they run in.
const flagDir = "-C"

// testedFile says app/'s tests may read the path: anything in the lane but a doc outside .claude/.
func testedFile(p string) bool {
	return !strings.HasPrefix(p, localPrefix) && (!strings.HasSuffix(p, ".md") || strings.HasPrefix(p, ".claude/"))
}

// apiSource says the path is Go source of a package app/tygo.yaml turns into ui/src/api types.
func apiSource(wt string) func(string) bool {
	data, err := os.ReadFile(filepath.Join(wt, "app", "tygo.yaml"))
	if err != nil {
		return func(string) bool { return false }
	}

	var dirs []string

	for l := range strings.Lines(string(data)) {
		if pkg, ok := strings.CutPrefix(strings.TrimSpace(l), "- path: patrol/"); ok {
			dirs = append(dirs, "app/"+strings.TrimSpace(pkg)+"/")
		}
	}

	return func(p string) bool {
		return strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") && slices.ContainsFunc(dirs, func(d string) bool {
			rest, ok := strings.CutPrefix(p, d)

			return ok && !strings.Contains(rest, "/")
		})
	}
}

const (
	checkUITarget = "check-ui"
	uiDocs        = "docs/ui/"
)

// npmUI is `npm --prefix dir/ui run` with the arguments.
func npmUI(dir string, args ...string) []string {
	return append([]string{npmBin, flagPrefix, filepath.Join(dir, "ui"), actRun}, args...)
}

// QuickCommands are the lint and type checks a coder's round is held to before review: vet and lint of the packages of
// the changed Go files, the page's lint of the changed files, typecheck and format check, the marked UI tests on a ui/
// or docs/ui change, and the contract tests.
func QuickCommands(wt string, changed []string) []Cmd {
	var (
		out  []Cmd
		pkgs []string
		ui   []string
		page bool
		docs bool
	)

	for _, p := range changed {
		switch {
		case strings.HasPrefix(p, uiDocs):
			docs = true
		case strings.HasPrefix(p, "app/") && strings.HasSuffix(p, ".go"):
			dir := "."
			if d := filepath.Dir(strings.TrimPrefix(p, "app/")); d != "." {
				dir = "./" + d
			}

			if _, err := os.Stat(filepath.Join(wt, "app", dir)); err == nil {
				pkgs = append(pkgs, dir)
			}
		case strings.HasPrefix(p, "ui/"):
			page = true

			_, err := os.Stat(filepath.Join(wt, p))

			if err == nil && slices.Contains([]string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs"}, filepath.Ext(p)) {
				ui = append(ui, strings.TrimPrefix(p, "ui/"))
			}
		}
	}

	slices.Sort(pkgs)

	if pkgs = slices.Compact(pkgs); len(pkgs) > 0 {
		out = append(out, makeCheck(wt, "app-vet", "app-lint", "PKGS="+strings.Join(pkgs, " ")))
	}

	if page {
		npm := func(args ...string) Cmd {
			return Cmd{Argv: npmUI(wt, args...)}
		}

		if len(ui) > 0 {
			out = append(out, npm(append([]string{"lint:files", argsEnd}, ui...)...))
		}

		out = append(out, npm("typecheck"), npm("format:check"))
	}

	if page || docs {
		// A bare `run test` is the whole suite.
		if files := markedUITests(wt); len(files) > 0 {
			out = append(out, Cmd{Argv: uiArgv(wt, files)})
		}
	}

	if slices.ContainsFunc(changed, testedFile) {
		if names, dirs := contractTests(wt); len(names) > 0 {
			// The target is not last, so makeTarget does not take this for app-test: no stress, no app-test share.
			out = append(out, makeCheck(wt, appTestTarget, "TEST_RUN=^("+strings.Join(names, "|")+")$$",
				"PKGS="+strings.Join(dirs, " ")))
		}
	}

	if len(out) == 0 {
		out = append(out, inDir(gitBin, wt, diffWord, diffCheckFlag, "main"))
	}

	return out
}

const quickMark = "// patrol:quick"

// markedUITests are the test files of the worktree's ui/src holding the quickMark line, sorted, relative to ui/.
func markedUITests(wt string) []string {
	ui := os.DirFS(filepath.Join(wt, "ui"))

	var out []string

	// The callback returns no error but the skips.
	_ = fs.WalkDir(ui, "src", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return fs.SkipDir
		case d.IsDir() || !strings.HasSuffix(p, ".test.ts") && !strings.HasSuffix(p, ".test.tsx"):
			return nil
		}

		src, err := fs.ReadFile(ui, p)
		if err == nil && slices.Contains(strings.Split(string(src), "\n"), quickMark) {
			out = append(out, p)
		}

		return nil
	})

	slices.Sort(out)

	return out
}

const contractFunc = "Contract"

// ContractTests are the tests of the worktree's app/ that call repotest.Contract, per package dir, both sorted.
func ContractTests(wt string) []touched.Pkg {
	byDir := map[string][]string{}

	eachCaller(wt, contractFunc, func(dir string, fn *ast.FuncDecl) {
		if fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") {
			byDir[dir] = append(byDir[dir], fn.Name.Name)
		}
	})

	out := make([]touched.Pkg, 0, len(byDir))

	for _, dir := range slices.Sorted(maps.Keys(byDir)) {
		slices.Sort(byDir[dir])
		out = append(out, touched.Pkg{Pkg: dir, Tests: byDir[dir]})
	}

	return out
}

// contractTests are ContractTests as the names and package dirs of one test run.
func contractTests(wt string) (names, pkgs []string) {
	for _, p := range ContractTests(wt) {
		names, pkgs = append(names, p.Tests...), append(pkgs, p.Pkg)
	}

	slices.Sort(names)

	return slices.Compact(names), pkgs
}

// eachCaller calls found with the package dir and the func of each func in app/'s test files that calls repotest's
// name; a file that does not read or parse is vet's to report.
func eachCaller(wt, name string, found func(dir string, fn *ast.FuncDecl)) {
	app := os.DirFS(filepath.Join(wt, "app"))

	// The callback returns no error but the skips.
	_ = fs.WalkDir(app, ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil, d.IsDir() && d.Name() == "testdata":
			return fs.SkipDir
		case d.IsDir() || !strings.HasSuffix(p, "_test.go"):
			return nil
		}

		dir := path.Dir(p)
		if dir != "." {
			dir = "./" + dir
		}

		for _, fn := range callersIn(app, p, name) {
			found(dir, fn)
		}

		return nil
	})
}

func callersIn(app fs.FS, file, name string) []*ast.FuncDecl {
	src, err := fs.ReadFile(app, file)
	if err != nil || !bytes.Contains(src, []byte("repotest."+name+"(")) {
		return nil
	}

	f, _ := parser.ParseFile(token.NewFileSet(), file, src, parser.SkipObjectResolution)
	if f == nil {
		return nil
	}

	var out []*ast.FuncDecl

	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && callsRepotest(fn, name) {
			out = append(out, fn)
		}
	}

	return out
}

func callsRepotest(fn *ast.FuncDecl, name string) bool {
	found := false

	ast.Inspect(fn, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == name {
				x, ok := sel.X.(*ast.Ident)
				found = found || ok && x.Name == "repotest"
			}
		}

		return !found
	})

	return found
}

// Commands are the checks the changed paths call for, local's after them: Go's for app/, the page's for ui/, a docs/ui
// path counting as ui/, else the whitespace check of the lane.
func Commands(wt string, changed []string, local []Cmd) []Cmd {
	var out []Cmd

	ui := slices.ContainsFunc(changed, func(p string) bool {
		return strings.HasPrefix(p, "ui/") || strings.HasPrefix(p, uiDocs)
	})
	lane := slices.ContainsFunc(changed, func(p string) bool { return !strings.HasPrefix(p, localPrefix) })

	// app/ tests read the whole tree, so all of them run unless only docs outside .claude/ changed.
	if slices.ContainsFunc(changed, testedFile) {
		out = append(out, makeChecks(wt, "check-app", "app-vet", "app-test", "app-lint")...)
	}

	if ui || slices.ContainsFunc(changed, apiSource(wt)) {
		out = append(out, makeChecks(wt, checkUITarget, "ui-types", "ui-check", "ui-bundle")...)
	}

	if len(out) == 0 && (lane || len(local) == 0) {
		out = append(out, inDir(gitBin, wt, diffWord, diffCheckFlag, "main"))
	}

	return append(out, local...)
}
