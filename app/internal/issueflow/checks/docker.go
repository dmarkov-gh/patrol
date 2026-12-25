package checks

import (
	"context"
	"fmt"
	"go/ast"
	"slices"
	"strings"
)

const (
	dockerFunc = "Docker"
	pkgsVar    = "PKGS="
	goTestVerb = "test"
)

// dockerFor starts docker when argv runs a package of wt whose tests need it.
func (r *Checks) dockerFor(ctx context.Context, wt string, argv []string) error {
	if !needsDocker(wt, argv) {
		return nil
	}

	if err := r.host.DockerUp(ctx); err != nil {
		return fmt.Errorf("docker for the tests: %w", err)
	}

	return nil
}

// needsDocker says argv runs the tests of a package of wt's app/ that calls repotest.Docker.
func needsDocker(wt string, argv []string) bool {
	pkgs, ok := testedPkgs(argv)
	if !ok {
		return false
	}

	found := false

	eachCaller(wt, dockerFunc, func(dir string, _ *ast.FuncDecl) {
		found = found || len(pkgs) == 0 || slices.ContainsFunc(pkgs, func(p string) bool { return coversPkg(p, dir) })
	})

	return found
}

// testedPkgs are the Go packages whose tests argv runs, none for all of them; ok is false for a command without Go tests.
func testedPkgs(argv []string) (pkgs []string, ok bool) {
	if len(argv) == 0 {
		return nil, false
	}

	switch argv[0] {
	case goBin:
		return argv[len(argv)-1:], slices.Contains(argv, goTestVerb)
	case makeBin:
		for _, a := range argv {
			if list, found := strings.CutPrefix(a, pkgsVar); found {
				pkgs = strings.Fields(list)
			}
		}

		return pkgs, slices.Contains(argv, appTestTarget) || slices.Contains(argv, checkAppTarget)
	}

	return nil, false
}

// coversPkg says the package argument p, an import path or a dir under app/, names dir or a tree holding it.
func coversPkg(p, dir string) bool {
	p, dir = strings.TrimPrefix(strings.TrimPrefix(p, "patrol/"), "./"), strings.TrimPrefix(dir, "./")

	if tree, ok := strings.CutSuffix(p, "..."); ok {
		return strings.HasPrefix(dir+"/", tree)
	}

	return p == dir
}
