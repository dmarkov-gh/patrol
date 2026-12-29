package featurelist_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"

	"patrol/internal/features"
	"patrol/internal/repotest"
)

const (
	featurePrefix = "patrol/features/"
	compositeRoot = "patrol/internal/app"
	featureList   = "patrol/internal/featurelist"
)

// isComposite says pkg wires features together: the composition root and the generated feature list.
func isComposite(pkg string) bool { return pkg == compositeRoot || pkg == featureList }

// featureOf is the feature a package under patrol/features belongs to, "" for any other package.
func featureOf(pkg string) string {
	rest, ok := strings.CutPrefix(pkg, featurePrefix)
	if !ok {
		return ""
	}

	name, _, _ := strings.Cut(rest, "/")

	return name
}

// importFaults lists, sorted, each import of a feature the importer may not make: a feature may import only itself, as
// needs and parents are names, not imports; a core package may import none, but the composition root.
func importFaults(imports map[string][]string, set features.Set) []string {
	var faults []string

	for _, pkg := range slices.Sorted(maps.Keys(imports)) {
		own := featureOf(pkg)
		if _, known := set[own]; own != "" && !known {
			faults = append(faults, fmt.Sprintf("%s: no manifest feature %q", pkg, own))
		}

		for _, imp := range imports[pkg] {
			if fault := importFault(pkg, imp, set); fault != "" {
				faults = append(faults, fault)
			}
		}
	}

	return faults
}

// internalImportFault is the fault of a feature importing patrol/internal, "" for none.
func internalImportFault(pkg, imp string) string {
	if featureOf(pkg) != "" && strings.HasPrefix(imp, "patrol/internal/") {
		return fmt.Sprintf("%s imports %s: imports patrol/internal; use the sdk", pkg, imp)
	}

	return ""
}

// importFault is the fault of pkg importing imp, "" for none.
func importFault(pkg, imp string, set features.Set) string {
	dep, own := featureOf(imp), featureOf(pkg)

	if fault := internalImportFault(pkg, imp); fault != "" {
		return fault
	}

	switch _, known := set[own]; {
	case dep == "":
		return ""
	case own == "":
		if isComposite(pkg) {
			return ""
		}

		return fmt.Sprintf("%s imports %s: a core package imports no feature", pkg, imp)
	case known && dep != own:
		return fmt.Sprintf("%s imports %s: a feature imports no other feature; name %q in needs and use the sdk", pkg, imp, dep)
	}

	return ""
}

// providerPkgs maps a provider client package, and its subpackages, to the feature that provides it.
var providerPkgs = map[string]string{
	"patrol/internal/jira":      "jira",
	"patrol/internal/gitlab":    "gitlab",
	"patrol/internal/dockercli": "docker",
	"patrol/internal/kindcli":   "kind",
}

// providerAllowlist holds today's "importer -> provider package" pairs outside the rule; it only shrinks.
var providerAllowlist = map[string]bool{}

// providerOf is the provider package and feature imp belongs to, "" for neither.
func providerOf(imp string) (pkg, feature string) {
	for p, f := range providerPkgs {
		if imp == p || strings.HasPrefix(imp, p+"/") {
			return p, f
		}
	}

	return "", ""
}

// providerImportOK reports whether pkg may import imp, a package of provider prov of feature.
func providerImportOK(pkg, imp, prov, feature string, allow map[string]bool) bool {
	own := featureOf(pkg)

	return pkg == prov || strings.HasPrefix(pkg, prov+"/") || own == feature || isComposite(pkg) ||
		allow[pkg+" -> "+imp]
}

// providerFaults lists, sorted, each provider import outside the rule, each allowlist pair without an import and
// each provider feature the manifest lacks or gives no role.
func providerFaults(imports map[string][]string, set features.Set, allow map[string]bool) []string {
	var faults []string

	for _, feature := range slices.Sorted(maps.Values(providerPkgs)) {
		if f, known := set[feature]; !known || f.Role == "" {
			faults = append(faults, fmt.Sprintf("provider feature %q: missing from the manifest or without a role", feature))
		}
	}

	seen := map[string]bool{}

	for _, pkg := range slices.Sorted(maps.Keys(imports)) {
		for _, imp := range imports[pkg] {
			prov, feature := providerOf(imp)
			if prov == "" {
				continue
			}

			seen[pkg+" -> "+imp] = true

			if !providerImportOK(pkg, imp, prov, feature, allow) {
				faults = append(faults, fmt.Sprintf("%s imports %s: feature %q provides it; use its role, not the client", pkg, imp, feature))
			}
		}
	}

	for _, pair := range slices.Sorted(maps.Keys(allow)) {
		if !seen[pair] {
			faults = append(faults, fmt.Sprintf("allowlist pair %q matches no import: remove it", pair))
		}
	}

	return faults
}

func TestFeatureImports(t *testing.T) {
	man := newManifest(t)
	t.Parallel()

	pkgs, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedImports}, "patrol/...")
	if err != nil {
		t.Fatalf("load packages: %v", err)
	}

	imports := map[string][]string{}

	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			t.Fatalf("package %s: %v", pkg.PkgPath, pkg.Errors[0])
		}

		imports[pkg.PkgPath] = slices.Sorted(maps.Keys(pkg.Imports))
	}

	for _, fault := range importFaults(imports, man.Builtin()) {
		t.Error(fault)
	}

	for _, fault := range providerFaults(imports, man.Builtin(), providerAllowlist) {
		t.Error(fault)
	}

	t.Logf("provider allowlist: %d pairs", len(providerAllowlist))
}

// flowBans are the packages each of engine, flowtest and the flows may not reach, through its tests' deps too.
var flowBans = map[string][]string{
	"engine":           {"issueflow", "partflow", "reviewflow", "gate", "area", "preview"},
	"flowtest":         {"issueflow", "partflow", "reviewflow"},
	"partflow":         {"issueflow", "reviewflow", "gate", "area", "preview"},
	"reviewflow":       {"issueflow", "partflow", "gate", "area", "preview"},
	"issueflow":        {"gate"},
	"issueflow/checks": {"issueflow", "issueflow/land", "partflow", "reviewflow"},
	"issueflow/land":   {"issueflow", "issueflow/checks", "partflow", "reviewflow", "gate"},
}

func TestFlowPackagesStandApart(t *testing.T) {
	t.Parallel()

	const internal = "patrol/internal/"

	patterns := make([]string, 0, len(flowBans))
	for _, name := range slices.Sorted(maps.Keys(flowBans)) {
		patterns = append(patterns, internal+name)
	}

	pkgs, err := packages.Load(&packages.Config{Mode: packages.NeedName | packages.NeedImports | packages.NeedDeps, Tests: true},
		patterns...)
	if err != nil {
		t.Fatalf("load packages: %v", err)
	}

	deps := map[string]map[string]bool{}

	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			t.Fatalf("package %s: %v", pkg.ID, pkg.Errors[0])
		}

		name := strings.TrimPrefix(strings.TrimSuffix(strings.TrimSuffix(pkg.PkgPath, ".test"), "_test"), internal)
		if deps[name] == nil {
			deps[name] = map[string]bool{}
		}

		packages.Visit([]*packages.Package{pkg}, func(p *packages.Package) bool {
			deps[name][p.PkgPath] = true

			return true
		}, nil)

		if pkg.ID == internal+"flowtest" && pkg.Imports[internal+"engine"] == nil {
			t.Error("flowtest does not import engine")
		}
	}

	for name, bans := range flowBans {
		if len(deps[name]) == 0 {
			t.Errorf("%s: not loaded", name)
		}

		for _, ban := range bans {
			if deps[name][internal+ban] {
				t.Errorf("%s reaches %s through its deps or its tests' deps", name, ban)
			}
		}
	}
}

func TestProviderFaults(t *testing.T) {
	t.Parallel()

	set := features.Set{
		"jira":   {Role: "tracker"},
		"gitlab": {Role: "forge"},
		"kind":   {Role: "cluster"},
		"docker": {Role: "runtime"},
		"other":  {},
	}
	jira := "patrol/internal/jira"
	stale := map[string]bool{"patrol/internal/y -> " + jira: true}

	for _, c := range []struct {
		name    string
		imports map[string][]string
		set     features.Set
		allow   map[string]bool
		want    int
	}{
		{"core imports provider", map[string][]string{"patrol/internal/x": {jira}}, set, nil, 1},
		{"feature outside needs", map[string][]string{"patrol/features/other": {jira}}, set, nil, 1},
		{"allowed importers", map[string][]string{
			"patrol/features/jira": {jira},
			"patrol/internal/app":  {jira},
			jira + "/jiratest":     {jira + "/sub"},
			"patrol/internal/y":    {jira},
		}, set, stale, 0},
		{"stale allowlist", map[string][]string{}, set, stale, 1},
		{"provider without role", map[string][]string{}, features.Set{"jira": {}, "kind": {Role: "cluster"}, "docker": {Role: "runtime"}}, nil, 2},
	} {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			t.Parallel()

			if got := providerFaults(c.imports, c.set, c.allow); len(got) != c.want {
				t.Errorf("providerFaults = %q, want %d faults", got, c.want)
			}
		})
	}
}

func TestImportFaults(t *testing.T) {
	t.Parallel()

	set := features.Set{
		"base":  {},
		"child": {Parent: "base"},
		"user":  {Needs: []string{"base"}},
		"solo":  {},
		"tasks": {},
	}

	for _, c := range []struct {
		name    string
		imports map[string][]string
		want    int
	}{
		{"feature imports feature", map[string][]string{"patrol/features/solo": {"patrol/features/base"}}, 1},
		{"need or parent import", map[string][]string{
			"patrol/features/user":  {"patrol/features/base"},
			"patrol/features/child": {"patrol/features/base/sub"},
		}, 2},
		{"own and sdk", map[string][]string{
			"patrol/features/solo":     {"patrol/features/solo/sub", "patrol/sdk"},
			"patrol/features/solo/sub": {"patrol/features/solo"},
		}, 0},
		{"core imports feature", map[string][]string{"patrol/internal/patrol": {"patrol/features/base"}}, 1},
		{"composition root", map[string][]string{"patrol/internal/app": {"patrol/features/base"}}, 0},
		{"feature imports internal", map[string][]string{"patrol/features/solo": {"patrol/internal/patrol"}}, 1},
		{"tasks imports internal", map[string][]string{"patrol/features/tasks": {"patrol/internal/patrol"}}, 1},
		{"unknown feature", map[string][]string{"patrol/features/nosuch": {"patrol/sdk"}}, 1},
	} {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			t.Parallel()

			if got := importFaults(c.imports, set); len(got) != c.want {
				t.Errorf("importFaults = %q, want %d faults", got, c.want)
			}
		})
	}
}

// coreDir is app/internal seen from this package; the name scan skips the composition root and the preview fixtures.
const (
	coreDir     = ".."
	corePrefix  = "patrol/internal/"
	rootDir     = "app"
	previewFile = "web/preview.go"
)

var (
	// gateCalls are the feature gates and lookups whose arguments name a feature.
	gateCalls = regexp.MustCompile(`^(ready|Ready|CheckReady|FeatureWhy|powerWait|LeadOf|WidgetsOf|OwnerOf\w*)$`)
	// featureVar is a variable holding a feature name; a bare name holds one only in a file that reads the features.
	featureVar = regexp.MustCompile(`^(feature|\w*Feature)$`)
	// otherConst is a constant naming a job, check, slot, route, page, command, class, event or service.
	otherConst = regexp.MustCompile(`^(Job|job|Check|check|Slot|slot|Route|route|Page|page|Cmd|cmd|Class|class|Event|event|Service|service)`)
	// featureFields are the fields that hold a feature name or a list of them.
	featureFields = []string{"Feature", "Features", "Parent"}
	// otherLists are the fields whose lists name routes, jobs, pages, kinds and checks.
	otherLists = []string{"Routes", "Jobs", "Pages", "Kinds", "Events", "Reads", "Checks", "Live", "Ready", "Commands", "Settings", "Agents"}
)

// nameScan finds the built-in feature names a core file states where it means a feature.
type nameScan struct {
	fset    *token.FileSet
	builtin map[string]bool
	consts  map[string]map[string]string // package path → constant → its string value
	pkg     string
	imports map[string]string // the file's import names → package paths
	reads   bool              // the file is of the features package or imports it
	skip    map[ast.Expr]bool // the lists of a field in otherLists or featureFields
	faults  []string
}

// setFile points the scan at f of package pkg.
func (s *nameScan) setFile(pkg string, f *ast.File) {
	s.pkg, s.imports = pkg, importNames(f)
	s.reads = pkg == corePrefix+"features" || slices.Contains(slices.Collect(maps.Values(s.imports)), corePrefix+"features")
}

// value is the string a literal or a constant states, with the constant's name; ok is false for any other expression.
func (s *nameScan) value(e ast.Expr) (val, constName string, ok bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", "", false
		}

		v, err := strconv.Unquote(e.Value)

		return v, "", err == nil
	case *ast.ParenExpr:
		return s.value(e.X)
	case *ast.Ident:
		v, found := s.consts[s.pkg][e.Name]

		return v, e.Name, found
	case *ast.SelectorExpr:
		if x, isIdent := e.X.(*ast.Ident); isIdent {
			v, found := s.consts[s.imports[x.Name]][e.Sel.Name]

			return v, e.Sel.Name, found
		}
	}

	return "", "", false
}

// names says e states a built-in feature name, not through a constant naming something else.
func (s *nameScan) names(e ast.Expr) bool {
	v, name, ok := s.value(e)

	return ok && s.builtin[v] && !otherConst.MatchString(name)
}

func (s *nameScan) fault(pos token.Pos, e ast.Expr, what string) {
	v, _, _ := s.value(e)
	s.faults = append(s.faults, fmt.Sprintf("%s: %q %s; find the feature by role, lead or ownership, or bind it in the composition root",
		s.fset.Position(pos), v, what))
}

// lastName is the identifier an identifier or selector ends with, "" for any other expression.
func lastName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	}

	return ""
}

func (s *nameScan) isFeatureVar(e ast.Expr) bool {
	if sel, ok := e.(*ast.SelectorExpr); ok {
		return sel.Sel.Name == "Feature"
	}

	id, ok := e.(*ast.Ident)

	return ok && (featureVar.MatchString(id.Name) || s.reads && id.Name == "name")
}

func (s *nameScan) node(n ast.Node) bool {
	switch n := n.(type) {
	case *ast.GenDecl:
		s.constDecl(n)
	case *ast.CompositeLit:
		s.composite(n)
	case *ast.AssignStmt:
		s.assign(n)
	case *ast.CallExpr:
		s.call(n)
	case *ast.IndexExpr:
		if lastName(n.X) == "Features" && s.names(n.Index) {
			s.fault(n.Index.Pos(), n.Index, "indexes Features")
		}
	case *ast.BinaryExpr:
		s.comparison(n)
	case *ast.SwitchStmt:
		s.cases(n)
	}

	return true
}

func (s *nameScan) assign(a *ast.AssignStmt) {
	for i, lhs := range a.Lhs {
		if i < len(a.Rhs) && slices.Contains(featureFields, lastName(lhs)) && s.names(a.Rhs[i]) {
			s.fault(a.Rhs[i].Pos(), a.Rhs[i], "set as "+lastName(lhs))
		}
	}
}

func (s *nameScan) call(c *ast.CallExpr) {
	if !gateCalls.MatchString(lastName(c.Fun)) {
		return
	}

	for _, arg := range c.Args {
		if s.names(arg) {
			s.fault(arg.Pos(), arg, "passed to "+lastName(c.Fun))
		}
	}
}

func (s *nameScan) constDecl(d *ast.GenDecl) {
	if d.Tok != token.CONST {
		return
	}

	for _, spec := range d.Specs {
		vs, _ := spec.(*ast.ValueSpec)
		for i, id := range vs.Names {
			if i < len(vs.Values) && strings.HasPrefix(strings.ToLower(id.Name), "feature") && s.names(vs.Values[i]) {
				s.fault(id.Pos(), vs.Values[i], "named by the constant "+id.Name)
			}
		}
	}
}

func (s *nameScan) composite(c *ast.CompositeLit) {
	if !s.skip[c] && s.featureList(c) {
		s.fault(c.Pos(), c.Elts[0], "heads a list of feature names")
	}

	module := strings.HasSuffix(lastName(c.Type), "Module")

	for _, el := range c.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			continue
		}

		key := lastName(kv.Key)

		switch {
		case slices.Contains(otherLists, key):
			s.skip[kv.Value] = true
		case slices.Contains(featureFields, key), module && key == "Name":
			s.skip[kv.Value] = true
			s.field(key, kv.Value)
		}
	}
}

// field faults a feature name a field holds, alone or in a list.
func (s *nameScan) field(key string, v ast.Expr) {
	if s.names(v) {
		s.fault(v.Pos(), v, "set as "+key)
	}

	if list, ok := v.(*ast.CompositeLit); ok {
		for _, el := range list.Elts {
			if s.names(el) {
				s.fault(el.Pos(), el, "listed in "+key)
			}
		}
	}
}

// featureList says c is a string list of two or more feature names, none of them a constant naming something else.
func (s *nameScan) featureList(c *ast.CompositeLit) bool {
	arr, ok := c.Type.(*ast.ArrayType)
	if !ok || lastName(arr.Elt) != "string" || len(c.Elts) < 2 {
		return false
	}

	return !slices.ContainsFunc(c.Elts, func(el ast.Expr) bool { return !s.names(el) })
}

func (s *nameScan) comparison(b *ast.BinaryExpr) {
	if b.Op != token.EQL && b.Op != token.NEQ {
		return
	}

	for _, pair := range [][2]ast.Expr{{b.X, b.Y}, {b.Y, b.X}} {
		if s.names(pair[0]) && s.isFeatureVar(pair[1]) {
			s.fault(pair[0].Pos(), pair[0], "compared with "+lastName(pair[1]))
		}
	}
}

func (s *nameScan) cases(sw *ast.SwitchStmt) {
	if sw.Tag == nil || !s.isFeatureVar(sw.Tag) {
		return
	}

	for _, st := range sw.Body.List {
		cc, _ := st.(*ast.CaseClause)
		for _, e := range cc.List {
			if s.names(e) {
				s.fault(e.Pos(), e, "a case of "+lastName(sw.Tag))
			}
		}
	}
}

// importNames maps each import of f to its path, by the name the file uses.
func importNames(f *ast.File) map[string]string {
	out := map[string]string{}

	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)

		name := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}

		out[name] = p
	}

	return out
}

// stringConsts are the string constants each package declares, by package path; a constant set from another resolves.
func stringConsts(pkgs map[string][]*ast.File) map[string]map[string]string {
	consts := map[string]map[string]string{}
	s := &nameScan{consts: consts}

	for pkg := range pkgs {
		consts[pkg] = map[string]string{}
	}

	for changed := true; changed; {
		changed = false

		for pkg, files := range pkgs {
			for _, f := range files {
				s.setFile(pkg, f)
				changed = s.addConsts(f) || changed
			}
		}
	}

	return consts
}

// addConsts enters the string constants of f it can resolve, saying whether it entered any.
func (s *nameScan) addConsts(f *ast.File) bool {
	added := false

	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}

		for _, spec := range gd.Specs {
			vs, _ := spec.(*ast.ValueSpec)
			for i, id := range vs.Names {
				if _, known := s.consts[s.pkg][id.Name]; known || i >= len(vs.Values) {
					continue
				}

				if v, _, ok := s.value(vs.Values[i]); ok {
					s.consts[s.pkg][id.Name], added = v, true
				}
			}
		}
	}

	return added
}

// scanNames lists, sorted, each built-in feature name the files of pkgs state where they mean a feature.
func scanNames(fset *token.FileSet, pkgs map[string][]*ast.File, builtin []string) []string {
	s := &nameScan{fset: fset, builtin: map[string]bool{}, consts: stringConsts(pkgs), skip: map[ast.Expr]bool{}}

	for _, name := range builtin {
		s.builtin[name] = true
	}

	for _, pkg := range slices.Sorted(maps.Keys(pkgs)) {
		for _, f := range pkgs[pkg] {
			s.setFile(pkg, f)
			ast.Inspect(f, s.node)
		}
	}

	slices.Sort(s.faults)

	return s.faults
}

// coreFiles parses the non-test Go files of app/internal by package path, but the composition root and the preview fixtures.
func coreFiles(fset *token.FileSet) (map[string][]*ast.File, error) {
	pkgs := map[string][]*ast.File{}

	err := filepath.WalkDir(coreDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		rel, _ := filepath.Rel(coreDir, path)
		rel = filepath.ToSlash(rel)

		switch {
		case d.IsDir() && (rel == rootDir || d.Name() == "testdata"):
			return filepath.SkipDir
		case d.IsDir() || !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") || rel == previewFile:
			return nil
		}

		f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if perr != nil {
			return perr
		}

		pkg := corePrefix + filepath.ToSlash(filepath.Dir(rel))
		pkgs[pkg] = append(pkgs[pkg], f)

		return nil
	})

	return pkgs, err
}

func TestCoreNamesNoFeature(t *testing.T) {
	repotest.Contract(t)
	man := newManifest(t)
	t.Parallel()

	fset := token.NewFileSet()

	pkgs, err := coreFiles(fset)
	if err != nil {
		t.Fatal(err)
	}

	if len(pkgs[corePrefix+"features"]) == 0 || len(pkgs[corePrefix+"patrol"]) == 0 || len(pkgs[corePrefix+rootDir]) != 0 {
		t.Fatalf("the scan read %d packages, want internal/features and internal/patrol without the composition root", len(pkgs))
	}

	for _, fault := range scanNames(fset, pkgs, man.Names()) {
		t.Error(fault)
	}
}

func TestFeatureNameFaults(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, src string
		want      int
	}{
		{"feature constant", `const FeatureTasks = "tasks"`, 1},
		{"lower feature constant", `const featureKind = "kind"`, 1},
		{"parent field", `var _ = row{Parent: "claude"}`, 1},
		{"feature field set", `func f(c *cause) { c.Feature = "pins" }`, 1},
		{"features list", `var _ = check{Features: []string{"jira", "os"}}`, 2},
		{"module name", `var _ = features.Module{Name: "net"}`, 1},
		{"gate argument", `func f() { ready("tasks") }`, 1},
		{"gate via a constant", "const tasksName = \"tasks\"\nfunc f() { p.CheckReady(tasksName) }", 1},
		{"features index", `var _ = a.Features["kind"]`, 1},
		{"comparison", "import \"patrol/internal/features\"\nfunc f(name string) bool { return name == \"repositories\" }", 1},
		{"name outside the features", `func f(name string) bool { return name == "repositories" }`, 0},
		{"gate with a job id", "const JobRollouts = \"rollouts\"\nfunc f() { OwnerOfJob(JobRollouts) }", 0},
		{"switch on a feature", `func f(feature string) { switch feature { case "docker", "x": } }`, 1},
		{"list of names", `var _ = []string{"jira", "gitlab"}`, 1},
		{"job ids", "const (\nJobJira = \"jira\"\nJobRollouts = \"rollouts\"\n)\nvar _ = []string{JobJira, JobRollouts}", 0},
		{"slot and route", `var _ = job{Slot: "tasks", Routes: []string{"tasks", "reviews"}}`, 0},
		{"json tag", "type t struct {\nA int `json:\"tasks\"`\n}", 0},
		{"import path", `import "patrol/features/tasks"`, 0},
		{"one name in a list", `var _ = []string{"patrol", "tasks"}`, 0},
		{"other comparison", `func f(kind string) bool { return kind == "events" }`, 0},
	} {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			t.Parallel()

			fset := token.NewFileSet()

			f, err := parser.ParseFile(fset, "fixture.go", "package fixture\n"+c.src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}

			builtin := []string{"tasks", "kind", "claude", "pins", "jira", "os", "net", "repositories", "docker", "gitlab", "rollouts", "events"}
			if got := scanNames(fset, map[string][]*ast.File{"fixture": {f}}, builtin); len(got) != c.want {
				t.Errorf("scanNames = %q, want %d faults", got, c.want)
			}
		})
	}
}
