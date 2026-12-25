// Package lintstale keys each Go package by its own files and the APIs of the in-module packages it imports:
// golangci-lint's cache keys one by its deps' files, so any edit in a core package reanalyzes every importer.
package lintstale

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Global are the files every package's key holds, relative to the module root.
var Global = []string{ //nolint:gochecknoglobals // a constant list
	".golangci.yml", "go.mod", "go.sum", "../tools/go.mod", "../tools/go.sum", "../scripts/lint",
}

// Package is one dir of Go files and its key.
type Package struct {
	Dir string // relative to the module root, "./"-prefixed
	Key string
}

// Packages are the module's package dirs under root, as go list walks them, each keyed by Global, its .go files and
// the APIs they import.
func Packages(root string) ([]Package, error) {
	global := sha256.New()
	fmt.Fprintf(global, "%s\x00%s\x00%s\x00", runtime.Version(), os.Getenv("GOFLAGS"), os.Getenv("CGO_ENABLED"))

	for _, name := range Global {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("lintstale: %w", err)
		}

		fmt.Fprintf(global, "%s\x00%d\x00", name, len(data))
		_, _ = global.Write(data)
	}

	base := global.Sum(nil)

	var pkgs []Package

	mod, err := newModule(root)
	if err != nil {
		return nil, err
	}

	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}

		if path != root && skipDir(path, d.Name()) {
			return filepath.SkipDir
		}

		key, ok, kerr := dirKey(base, mod, path)
		if kerr != nil || !ok {
			return kerr
		}

		rel, _ := filepath.Rel(root, path)
		pkgs = append(pkgs, Package{Dir: "./" + filepath.ToSlash(rel), Key: key})

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("lintstale: %w", err)
	}

	return pkgs, nil
}

// skipDir says go list's ./... leaves dir out: testdata, a dot or underscore name, or a nested module.
func skipDir(dir, name string) bool {
	if name == "testdata" || name == "node_modules" || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") {
		return true
	}

	_, err := os.Stat(filepath.Join(dir, "go.mod"))

	return err == nil
}

// dirKey hashes base, dir, each .go file of dir and the APIs they import; ok false when dir holds none.
func dirKey(base []byte, mod *module, dir string) (key string, ok bool, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false, err //nolint:wrapcheck // Packages wraps
	}

	names := make([]string, 0, len(entries))

	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".go") {
			names = append(names, e.Name())
		}
	}

	if len(names) == 0 {
		return "", false, nil
	}

	slices.Sort(names)

	rel, _ := filepath.Rel(mod.root, dir)
	h := sha256.New()
	_, _ = h.Write(base)
	fmt.Fprintf(h, "%s\x00", filepath.ToSlash(rel))

	var imports []string

	for _, name := range names {
		data, rerr := os.ReadFile(filepath.Join(dir, name))
		if rerr != nil {
			return "", false, rerr //nolint:wrapcheck // Packages wraps
		}

		fmt.Fprintf(h, "%s\x00%d\x00", name, len(data))
		_, _ = h.Write(data)

		imports = append(imports, mod.imports(data)...)
	}

	slices.Sort(imports)

	self := path.Join(mod.path, filepath.ToSlash(rel)) // an external test imports it; its files are in the key

	for _, imp := range slices.Compact(imports) {
		if imp != self {
			fmt.Fprintf(h, "%s\x00%s\x00", imp, mod.api(imp).sum)
		}
	}

	return hex.EncodeToString(h.Sum(nil)), true, nil
}

// Stale are the packages with no green stamp in stamps.
func Stale(stamps string, pkgs []Package) []Package {
	return slices.DeleteFunc(slices.Clone(pkgs), func(p Package) bool {
		_, err := os.Stat(filepath.Join(stamps, p.Key))

		return err == nil
	})
}

// Due are the packages to lint: every one when all, else the Stale ones.
func Due(stamps string, pkgs []Package, all bool) []Package {
	if all {
		return pkgs
	}

	return Stale(stamps, pkgs)
}

// Mark stamps pkgs green.
func Mark(stamps string, pkgs []Package) error {
	if err := os.MkdirAll(stamps, 0o700); err != nil {
		return fmt.Errorf("lintstale: %w", err)
	}

	for _, p := range pkgs {
		if err := os.WriteFile(filepath.Join(stamps, p.Key), nil, 0o600); err != nil {
			return fmt.Errorf("lintstale: %w", err)
		}
	}

	return nil
}
