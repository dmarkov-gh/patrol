package cli

import (
	"errors"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"
)

func TestSdkNeedsSymbols(t *testing.T) {
	t.Parallel()

	pkg := types.NewPackage("patrol/internal/store", "store")
	other := types.NewPackage("example.com/x", "x")
	scope := pkg.Scope()

	typ := types.NewTypeName(token.NoPos, pkg, "DB", nil)
	named := types.NewNamed(typ, types.NewStruct(nil, nil), nil)
	scope.Insert(typ)

	cst := types.NewConst(token.NoPos, pkg, "Max", types.Typ[types.Int], nil)
	scope.Insert(cst)

	fn := types.NewFunc(token.NoPos, pkg, "Open", types.NewSignatureType(nil, nil, nil, nil, nil, false))
	scope.Insert(fn)

	v := types.NewVar(token.NoPos, pkg, "Default", types.Typ[types.Int])
	scope.Insert(v)

	recv := types.NewVar(token.NoPos, pkg, "d", types.NewPointer(named))
	method := types.NewFunc(token.NoPos, pkg, "Close", types.NewSignatureType(recv, nil, nil, nil, nil, false))
	field := types.NewField(token.NoPos, pkg, "Name", types.Typ[types.String], false)
	foreign := types.NewFunc(token.NoPos, other, "Foo", types.NewSignatureType(nil, nil, nil, nil, nil, false))
	other.Scope().Insert(foreign)

	uses := map[*ast.Ident]types.Object{}

	for _, o := range []types.Object{typ, cst, fn, v, method, field, foreign, fn} {
		uses[ast.NewIdent(o.Name())] = o
	}

	got := needsSymbols(uses)

	want := map[string][]string{
		"type":  {"store.DB"},
		"const": {"store.Max"},
		"func":  {"store.DB.Close", "store.Open"},
		"var":   {"store.Default"},
	}

	for g, w := range want {
		if !slices.Equal(got[g], w) {
			t.Errorf("%s = %v, want %v", g, got[g], w)
		}
	}

	if len(got) != len(want) {
		t.Errorf("groups = %v, want %d", got, len(want))
	}
}

func TestSdkNeedsUnknownFeature(t *testing.T) {
	t.Parallel()

	known := []string{"alpha", "beta"}

	if err := checkFeature("alpha", known); err != nil {
		t.Fatalf("known: %v", err)
	}

	err := checkFeature("nope", known)

	var ee exitError
	if !errors.As(err, &ee) || ee.code != exitUsage {
		t.Fatalf("err = %v, want exitUsage", err)
	}

	if !strings.Contains(err.Error(), "alpha, beta") {
		t.Errorf("err = %q lacks the known list", err)
	}
}
