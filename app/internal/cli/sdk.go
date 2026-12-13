package cli

import (
	"fmt"
	"go/ast"
	"go/types"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
)

const internalPrefix = "patrol/internal/"

const (
	kindType  = "type"
	kindConst = "const"
	kindFunc  = "func"
	kindVar   = "var"
)

// SdkCmd is `patrol sdk`.
type SdkCmd struct {
	Needs SdkNeedsCmd `cmd:"" help:"the patrol/internal symbols a feature uses, grouped by kind; read-only"`
}

// SdkNeedsCmd is `patrol sdk needs`.
type SdkNeedsCmd struct {
	Name string `arg:"" help:"the feature"`
}

// Run prints the patrol/internal symbols the feature's packages use, one group per kind.
func (c *SdkNeedsCmd) Run(k *Ctx) error {
	known, err := knownFeatures(k.Root)
	if err != nil {
		return err
	}

	err = checkFeature(c.Name, known)
	if err != nil {
		return err
	}

	pkgs, err := packages.Load(&packages.Config{
		Mode: packages.NeedName | packages.NeedImports | packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo,
		Dir:  filepath.Join(k.Root, "app"),
		Env:  append(os.Environ(), "GOFLAGS=-trimpath"),
	}, "./features/"+c.Name+"/...")
	if err != nil {
		return fmt.Errorf("load feature %s: %w", c.Name, err)
	}

	uses := map[*ast.Ident]types.Object{}

	for _, pkg := range pkgs {
		if len(pkg.Errors) > 0 {
			return fmt.Errorf("package %s: %w", pkg.PkgPath, pkg.Errors[0])
		}

		maps.Copy(uses, pkg.TypesInfo.Uses)
	}

	syms := needsSymbols(uses)

	for _, g := range []string{kindType, kindConst, kindFunc, kindVar} {
		if len(syms[g]) == 0 {
			continue
		}

		fmt.Fprintln(os.Stdout, strings.ToUpper(g))

		for _, s := range syms[g] {
			fmt.Fprintln(os.Stdout, "  "+s)
		}
	}

	return nil
}

// knownFeatures lists the directories of app/features, sorted.
func knownFeatures(root string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, "app", "features"))
	if err != nil {
		return nil, fmt.Errorf("read features: %w", err)
	}

	var names []string

	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}

	slices.Sort(names)

	return names, nil
}

// checkFeature refuses a name outside known with exitUsage and the known names.
func checkFeature(name string, known []string) error {
	if slices.Contains(known, name) {
		return nil
	}

	return exitError{fmt.Errorf("no feature %q: known are %s", name, strings.Join(known, ", ")), exitUsage}
}

// needsSymbols groups the package-level patrol/internal objects in uses by kind as sorted, unique `pkg.Symbol`;
// struct fields, locals and other packages' objects are left out.
func needsSymbols(uses map[*ast.Ident]types.Object) map[string][]string {
	sets := map[string]map[string]bool{}

	for _, obj := range uses {
		if obj.Pkg() == nil || !strings.HasPrefix(obj.Pkg().Path(), internalPrefix) {
			continue
		}

		group, name := symbolOf(obj)
		if group == "" {
			continue
		}

		if sets[group] == nil {
			sets[group] = map[string]bool{}
		}

		sets[group][strings.TrimPrefix(obj.Pkg().Path(), internalPrefix)+"."+name] = true
	}

	out := map[string][]string{}

	for g, set := range sets {
		for s := range set {
			out[g] = append(out[g], s)
		}

		slices.Sort(out[g])
	}

	return out
}

// symbolOf returns the kind and name of obj, or "" for a field, local or other object.
func symbolOf(obj types.Object) (group, name string) {
	if f, ok := obj.(*types.Func); ok {
		if n := methodOf(f); n != "" {
			return kindFunc, n
		}
	}

	if v, ok := obj.(*types.Var); ok && v.IsField() {
		return "", ""
	}

	if obj.Parent() != obj.Pkg().Scope() {
		return "", ""
	}

	switch obj.(type) {
	case *types.TypeName:
		return kindType, obj.Name()
	case *types.Const:
		return kindConst, obj.Name()
	case *types.Var:
		return kindVar, obj.Name()
	case *types.Func:
		return kindFunc, obj.Name()
	}

	return "", ""
}

// methodOf returns Type.Method for a method with a named receiver, else "".
func methodOf(f *types.Func) string {
	sig, _ := f.Type().(*types.Signature)
	if sig == nil || sig.Recv() == nil {
		return ""
	}

	t := sig.Recv().Type()
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}

	if n, ok := t.(*types.Named); ok {
		return n.Obj().Name() + "." + f.Name()
	}

	return ""
}
