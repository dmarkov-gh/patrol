package featurelist_test

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/packages"

	"patrol/internal/dashboard"
	"patrol/internal/featurelist"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/store/storetest"
)

const (
	journalPkg      = "patrol/internal/journal"
	prunedKindFn    = "patrol/internal/dashboard.PrunedKind"
	sdkPrunedKindFn = "patrol/sdk/page.PrunedKind"
	previewPkg      = "patrol/internal/web" // its preview events are fixtures, never recorded
)

// goScan is the kinds the Go code writes and the kind expressions the scan could not resolve.
type goScan struct {
	kinds      []string
	unresolved []string
	err        error
}

type (
	// funnel is the index-th parameter of a function that reaches a journal event's kind.
	funnel struct {
		fn  string
		idx int
	}

	scope struct {
		info *types.Info
		fn   *ast.FuncDecl
		fset *token.FileSet
	}

	site struct {
		scope scope
		call  *ast.CallExpr
	}

	scan struct {
		man        *features.Manifest
		kinds      map[string]bool
		unresolved []string
		params     map[*types.Var]funnel
		calls      map[string][]site
		valueUses  map[string][]string
		walkedVars map[*types.Var]bool
		seen       map[funnel]bool
		queue      []funnel
	}
)

var triggerKind = regexp.MustCompile(`(?s)INSERT INTO event \(at, kind[^)]*\)\s*VALUES\s*\(\s*[^,]+,\s*'([^']*)'(\s*\|\|)?`)

// goWritten type-checks the whole module, so it runs once.
var goWritten = sync.OnceValue(goSideKinds)

// writtenKinds is every kind the Go code and the schema's triggers write; a prefix a trigger builds is "x.*".
func writtenKinds(t *testing.T) []string {
	t.Helper()

	g := goWritten()
	if g.err != nil {
		t.Fatal(g.err)
	}

	return slices.Compact(slices.Sorted(slices.Values(slices.Concat(g.kinds, triggerKinds(t)))))
}

func triggerKinds(t *testing.T) []string {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	rows, err := db.QueryContext(t.Context(), `SELECT sql FROM sqlite_master WHERE type = 'trigger'`)
	if err != nil {
		t.Fatalf("triggers: %v", err)
	}

	defer rows.Close()

	var out []string

	for rows.Next() {
		var body string
		if err = rows.Scan(&body); err != nil {
			t.Fatalf("trigger: %v", err)
		}

		for _, m := range triggerKind.FindAllStringSubmatch(body, -1) {
			if m[2] != "" {
				m[1] += "*"
			}

			out = append(out, m[1])
		}
	}

	if err = rows.Err(); err != nil {
		t.Fatalf("triggers: %v", err)
	}

	return out
}

func goSideKinds() goScan {
	man, merr := featurelist.Manifest(nil)
	if merr != nil {
		return goScan{err: merr}
	}

	cfg := &packages.Config{Mode: packages.NeedName | packages.NeedFiles | packages.NeedImports | packages.NeedSyntax |
		packages.NeedTypes | packages.NeedTypesInfo}

	pkgs, err := packages.Load(cfg, "patrol/...")
	if err != nil {
		return goScan{err: fmt.Errorf("load packages: %w", err)}
	}

	s := &scan{man: man,
		kinds: map[string]bool{}, params: map[*types.Var]funnel{}, calls: map[string][]site{},
		valueUses: map[string][]string{}, walkedVars: map[*types.Var]bool{}, seen: map[funnel]bool{},
	}

	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			return goScan{err: fmt.Errorf("package %s: %w", pkg.PkgPath, pkg.Errors[0])}
		}

		s.index(pkg)
	}

	for _, pkg := range pkgs {
		s.seed(pkg)
	}

	for len(s.queue) > 0 {
		f := s.queue[0]
		s.queue = s.queue[1:]

		for _, st := range s.calls[f.fn] {
			if f.idx >= len(st.call.Args) {
				s.bad(st.scope, st.call.Pos(), "call of "+f.fn+" without argument "+strconv.Itoa(f.idx))

				continue
			}

			s.resolve(st.scope, st.call.Args[f.idx])
		}

		for _, pos := range s.valueUses[f.fn] {
			s.unresolved = append(s.unresolved, pos+": "+f.fn+" carries a kind and is used as a value")
		}
	}

	return goScan{kinds: slices.Sorted(maps.Keys(s.kinds)), unresolved: slices.Compact(slices.Sorted(slices.Values(s.unresolved)))}
}

// index records each function's parameters and every call by its callee, and the uses of a function outside a call.
func (s *scan) index(pkg *packages.Package) {
	callee := map[*ast.Ident]bool{}

	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fd, _ := decl.(*ast.FuncDecl)
			sc := scope{info: pkg.TypesInfo, fn: fd, fset: pkg.Fset}

			if fd != nil {
				s.indexParams(pkg.TypesInfo, fd)
			}

			ast.Inspect(decl, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}

				if id := calleeIdent(call.Fun); id != nil {
					callee[id] = true

					if fn, ok := pkg.TypesInfo.Uses[id].(*types.Func); ok {
						s.calls[fn.FullName()] = append(s.calls[fn.FullName()], site{sc, call})
					}
				}

				return true
			})
		}
	}

	for id, obj := range pkg.TypesInfo.Uses {
		if fn, ok := obj.(*types.Func); ok && !callee[id] {
			s.valueUses[fn.FullName()] = append(s.valueUses[fn.FullName()], pkg.Fset.Position(id.Pos()).String())
		}
	}
}

func calleeIdent(fun ast.Expr) *ast.Ident {
	switch f := ast.Unparen(fun).(type) {
	case *ast.Ident:
		return f
	case *ast.SelectorExpr:
		return f.Sel
	}

	return nil
}

func (s *scan) indexParams(info *types.Info, fd *ast.FuncDecl) {
	fn, ok := info.Defs[fd.Name].(*types.Func)
	if !ok {
		return
	}

	idx := 0

	for _, field := range fd.Type.Params.List {
		if len(field.Names) == 0 {
			idx++

			continue
		}

		for _, name := range field.Names {
			if v, ok := info.Defs[name].(*types.Var); ok {
				s.params[v] = funnel{fn.FullName(), idx}
			}

			idx++
		}
	}
}

// seed resolves the kind of every journal.Event literal and of every assignment to an Event's Kind field.
func (s *scan) seed(pkg *packages.Package) {
	if pkg.PkgPath == previewPkg {
		return
	}

	for _, file := range pkg.Syntax {
		for _, decl := range file.Decls {
			fd, _ := decl.(*ast.FuncDecl)
			sc := scope{info: pkg.TypesInfo, fn: fd, fset: pkg.Fset}

			ast.Inspect(decl, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.CompositeLit:
					if isEvent(pkg.TypesInfo.TypeOf(x)) {
						s.seedLiteral(sc, x)
					}
				case *ast.AssignStmt:
					s.seedAssign(sc, x)
				}

				return true
			})
		}
	}
}

func (s *scan) seedAssign(sc scope, as *ast.AssignStmt) {
	if len(as.Rhs) != len(as.Lhs) {
		return
	}

	for i, lhs := range as.Lhs {
		if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "Kind" && isEvent(sc.info.TypeOf(sel.X)) {
			s.resolve(sc, as.Rhs[i])
		}
	}
}

func (s *scan) seedLiteral(sc scope, lit *ast.CompositeLit) {
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			s.bad(sc, lit.Pos(), "journal.Event literal without field names")

			return
		}

		if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Kind" {
			s.resolve(sc, kv.Value)
		}
	}
}

func isEvent(t types.Type) bool {
	if ptr, ok := types.Unalias(t).(*types.Pointer); ok {
		t = ptr.Elem()
	}

	named, ok := types.Unalias(t).(*types.Named)

	return ok && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == journalPkg && named.Obj().Name() == "Event"
}

func (s *scan) bad(sc scope, pos token.Pos, why string) {
	s.unresolved = append(s.unresolved, sc.fset.Position(pos).String()+": "+why)
}

// resolve adds the string values the expression takes; a parameter makes its function a funnel, a local variable
// resolves through its assignments, and anything else is unresolved.
func (s *scan) resolve(sc scope, e ast.Expr) {
	if tv := sc.info.Types[e]; tv.Value != nil && tv.Value.Kind() == constant.String {
		s.kinds[constant.StringVal(tv.Value)] = true

		return
	}

	switch x := ast.Unparen(e).(type) {
	case *ast.BinaryExpr:
		if !s.prefixKind(sc, x) {
			s.bad(sc, e.Pos(), fmt.Sprintf("kind is a %T", e))
		}
	case *ast.Ident:
		s.resolveIdent(sc, x)
	case *ast.CallExpr:
		if !s.expandPrunedKind(sc, x) {
			s.bad(sc, e.Pos(), "kind is a call")
		}
	default:
		s.bad(sc, e.Pos(), fmt.Sprintf("kind is a %T", e))
	}
}

// prefixKind adds "x.*" for a kind built as a constant "x." plus any string.
func (s *scan) prefixKind(sc scope, b *ast.BinaryExpr) bool {
	tv := sc.info.Types[b.X]
	if b.Op != token.ADD || tv.Value == nil || tv.Value.Kind() != constant.String {
		return false
	}

	prefix := constant.StringVal(tv.Value)
	if !strings.HasSuffix(prefix, ".") {
		return false
	}

	s.kinds[prefix+"*"] = true

	return true
}

func (s *scan) resolveIdent(sc scope, id *ast.Ident) {
	v, ok := sc.info.Uses[id].(*types.Var)
	if !ok {
		s.bad(sc, id.Pos(), "kind is not a constant or variable")

		return
	}

	if f, ok := s.params[v]; ok {
		if !s.seen[f] {
			s.seen[f] = true
			s.queue = append(s.queue, f)
		}

		return
	}

	s.resolveVar(sc, v, id)
}

// expandPrunedKind adds the kind of each prune job when the call is dashboard.PrunedKind.
func (s *scan) expandPrunedKind(sc scope, call *ast.CallExpr) bool {
	id := calleeIdent(call.Fun)
	if id == nil {
		return false
	}

	fn, ok := sc.info.Uses[id].(*types.Func)
	if !ok || (fn.FullName() != prunedKindFn && fn.FullName() != sdkPrunedKindFn) {
		return false
	}

	for _, job := range dashboard.PruneJobs(s.man) {
		s.kinds[dashboard.PrunedKind(s.man.OwnerOfJob(job))] = true
	}

	return true
}

// resolveVar resolves every value assigned to a local variable in its function.
func (s *scan) resolveVar(sc scope, v *types.Var, at *ast.Ident) {
	if sc.fn == nil || sc.fn.Body == nil || v.Parent() == v.Pkg().Scope() {
		s.bad(sc, at.Pos(), "kind is a package variable")

		return
	}

	if s.walkedVars[v] {
		return
	}

	s.walkedVars[v] = true

	found := false

	ast.Inspect(sc.fn.Body, func(n ast.Node) bool {
		if s.assignsVar(sc, v, n) {
			found = true
		}

		return true
	})

	if !found {
		s.bad(sc, at.Pos(), "kind is a variable never assigned in its function")
	}
}

// assignsVar resolves what the node assigns to v; it reports whether the node assigns to v at all.
func (s *scan) assignsVar(sc scope, v *types.Var, n ast.Node) bool {
	switch x := n.(type) {
	case *ast.AssignStmt:
		return s.assignedTo(sc, v, x.Lhs, x.Rhs)
	case *ast.ValueSpec:
		names := make([]ast.Expr, len(x.Names))
		for i, id := range x.Names {
			names[i] = id
		}

		return s.assignedTo(sc, v, names, x.Values)
	case *ast.RangeStmt:
		return s.assignedTo(sc, v, []ast.Expr{x.Key, x.Value}, nil)
	}

	return false
}

func (s *scan) assignedTo(sc scope, v *types.Var, lhs, rhs []ast.Expr) bool {
	found := false

	for i, e := range lhs {
		if id, ok := e.(*ast.Ident); ok && refersTo(sc.info, id, v) {
			found = true

			s.assigned(sc, rhs, i, len(lhs), id)
		}
	}

	return found
}

func (s *scan) assigned(sc scope, rhs []ast.Expr, i, n int, id *ast.Ident) {
	if len(rhs) != n {
		s.bad(sc, id.Pos(), "kind is a range variable, a zero value or set from a multi-value expression")

		return
	}

	s.resolve(sc, rhs[i])
}

func refersTo(info *types.Info, id *ast.Ident, v *types.Var) bool {
	return info.Defs[id] == v || info.Uses[id] == v
}

func TestWrittenKindsResolve(t *testing.T) {
	t.Parallel()

	g := goWritten()
	if g.err != nil {
		t.Fatal(g.err)
	}

	for _, u := range g.unresolved {
		t.Errorf("unresolved kind: %s", u)
	}

	kinds := writtenKinds(t)

	for _, anchor := range []string{"item.state", "planner.asked", "patrol", "tasks.pruned", "session.busy", "session.*", "call.denied",
		"rollout.*"} {
		if !slices.Contains(kinds, anchor) {
			t.Errorf("the scan missed %s; found %s", anchor, strings.Join(kinds, " "))
		}
	}
}
