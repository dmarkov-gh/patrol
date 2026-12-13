// Command localgen makes each enabled local feature of config.yml a module of the root's go.work and imports those that
// compile from zz_local.go; one that fails, a feature importing patrol/internal/... included, is out, with its why.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	// localgen must see the Go-declared features patrol does.
	"patrol/internal/featurelist"
	"patrol/internal/localfeatures"
)

const (
	zzFile    = "cmd/patrol/zz_local.go"
	workFile  = "go.work"
	modPrefix = "local/features/" // a feature's module path is modPrefix+name, outside patrol/ so the internal rule bites
	whyBytes  = 1500
	fileMode  = fs.FileMode(0o600)
	dirMode   = fs.FileMode(0o750)
	argCount  = 2 // the program and the patrol root
	exitUsage = 2
)

// localPagesFile lists, under the patrol root, the local features whose ui/index.tsx the page bundles.
const localPagesFile = "ui/local-pages.json"

var errGoMod = errors.New("go.mod")

func main() {
	if len(os.Args) != argCount {
		fmt.Fprintln(os.Stderr, "usage: localgen ROOT, run from app/")
		os.Exit(exitUsage)
	}

	app, err := os.Getwd()
	if err == nil {
		err = generate(context.Background(), os.Args[1], app)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "localgen: %v\n", err)
		os.Exit(1)
	}
}

// generate writes root/go.work with app and the enabled local features that build as modules of it, and
// app/cmd/patrol/zz_local.go.
func generate(ctx context.Context, root, app string) error {
	man, err := featurelist.Manifest(nil)
	if err != nil {
		return err
	}

	rows, _ := localfeatures.ReadRows(filepath.Join(root, "config.yml"), man.Names()) // the new binary's config check names the error

	goVer, err := goVersion(filepath.Join(app, "go.mod"))
	if err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "localgen-")
	if err != nil {
		return fmt.Errorf("make temp dir: %w", err)
	}

	defer os.RemoveAll(tmp)

	var built []string

	off := map[string]string{}

	for i := range rows {
		if !rows[i].Enable {
			continue
		}

		name := rows[i].Name

		why := missing(&rows[i], root)
		if why == "" {
			why = compile(ctx, tmp, goVer, app, filepath.Join(root, filepath.FromSlash(localfeatures.Dir), name), name)
		}

		if why != "" {
			off[name] = why

			continue
		}

		built = append(built, name)
	}

	if err := writeWork(root, app, goVer, built); err != nil {
		return err
	}

	if err := writeIfChanged(filepath.Join(app, filepath.FromSlash(zzFile)), zzLocal(built, off)); err != nil {
		return err
	}

	return writeUnder(root, localPagesFile, localPagesList(root, built))
}

// missing is why a row whose external path is no dir is off, else "".
func missing(row *localfeatures.Row, root string) string {
	if !row.External() {
		return ""
	}

	src := row.Source(root)

	fi, err := os.Stat(src) //nolint:gosec // the path the user's config.yml names

	switch {
	case err != nil:
		return "path: " + err.Error()
	case !fi.IsDir():
		return "path: " + src + " is no directory"
	}

	return ""
}

// writeWork writes root's go.work naming app and the built features, or removes it when none built.
func writeWork(root, app, goVer string, built []string) error {
	path := filepath.Join(root, workFile)

	if len(built) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) { //nolint:gosec // the patrol root is the build's own argument
			return fmt.Errorf("remove %s: %w", path, err)
		}

		return nil
	}

	rel, err := filepath.Rel(root, app)
	if err != nil {
		return fmt.Errorf("go.work: %w", err)
	}

	dirs := []string{"./" + filepath.ToSlash(rel)}
	for _, name := range built {
		dirs = append(dirs, "./local/features/"+name)
	}

	return writeIfChanged(path, workText(goVer, dirs))
}

// workText is a go.work of the go version using dirs.
func workText(goVer string, dirs []string) []byte {
	var b strings.Builder

	b.WriteString("go " + goVer + "\n\nuse (\n")

	for _, d := range dirs {
		b.WriteString("\t" + strconv.Quote(d) + "\n")
	}

	b.WriteString(")\n")

	return []byte(b.String())
}

// goVersion is the go line of the go.mod at file.
func goVersion(file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", file, err)
	}

	for line := range strings.SplitSeq(string(data), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "go" {
			return f[1], nil
		}
	}

	return "", fmt.Errorf("%w: %s has no go line", errGoMod, file)
}

// modulePath is the module path of the go.mod in dir.
func modulePath(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod")) //nolint:gosec // a configured local feature's dir
	if err != nil {
		return "", fmt.Errorf("no go.mod: %w", err)
	}

	for line := range strings.SplitSeq(string(data), "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == "module" {
			return strings.Trim(f[1], "\"`"), nil
		}
	}

	return "", fmt.Errorf("%w: no module line", errGoMod)
}

// compile builds the module in dir beside app in a throwaway workspace and returns why it does not, else "".
func compile(ctx context.Context, tmp, goVer, app, dir, name string) (why string) {
	mod, err := modulePath(dir)
	if err != nil {
		return err.Error()
	}

	if mod != modPrefix+name {
		return fmt.Sprintf("go.mod module is %q, want %q", mod, modPrefix+name)
	}

	work := filepath.Join(tmp, name+".work")
	if err = os.WriteFile(work, workText(goVer, []string{app, dir}), fileMode); err != nil { //nolint:gosec // a checked name under tmp
		return err.Error()
	}

	cmd := exec.CommandContext(ctx, "go", "build", "-o", os.DevNull, "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK="+work, "PWD="+dir) // a PWD that is not dir would make go resolve symlinks and miss the workspace

	out, err := cmd.CombinedOutput()
	if err == nil {
		return ""
	}

	text := strings.TrimSpace(string(out))
	if len(text) > whyBytes {
		text = "…" + strings.ToValidUTF8(text[len(text)-whyBytes:], "")
	}

	if text == "" {
		text = err.Error()
	}

	return text
}

// writeUnder writes data to the slash path rel under root unless the file holds it already.
func writeUnder(root, rel string, data []byte) error {
	rt, err := os.OpenRoot(root)
	if err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}

	defer rt.Close()

	if err = rt.MkdirAll(filepath.Dir(filepath.FromSlash(rel)), dirMode); err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}

	if old, rerr := rt.ReadFile(rel); rerr == nil && bytes.Equal(old, data) {
		return nil
	}

	if err = rt.WriteFile(rel, data, fileMode); err != nil {
		return fmt.Errorf("write %s: %w", rel, err)
	}

	return nil
}

// localPagesList is the sorted JSON array of the built names whose local/features/NAME/ui/index.tsx exists under root.
func localPagesList(root string, built []string) []byte {
	names := []string{}

	if rt, err := os.OpenRoot(root); err == nil {
		for _, name := range built {
			if fi, serr := rt.Stat("local/features/" + name + "/ui/index.tsx"); serr == nil && fi.Mode().IsRegular() {
				names = append(names, name)
			}
		}

		_ = rt.Close()
	}

	slices.Sort(names)

	data, _ := json.Marshal(names) //nolint:errchkjson // a string slice always marshals

	return append(data, '\n')
}

// writeIfChanged writes data to path unless the file holds it already.
func writeIfChanged(path string, data []byte) error {
	dir, name := filepath.Split(path)

	if err := os.MkdirAll(dir, dirMode); err != nil { //nolint:gosec // the patrol root is the build's own argument
		return fmt.Errorf("write %s: %w", path, err)
	}

	rt, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	defer rt.Close()

	if old, rerr := rt.ReadFile(name); rerr == nil && bytes.Equal(old, data) {
		return nil
	}

	if err = rt.WriteFile(name, data, fileMode); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}

// zzLocal is zz_local.go: blank imports of the features that compiled and an init marking each one left out as off.
func zzLocal(built []string, off map[string]string) []byte {
	var b strings.Builder

	b.WriteString("// Code generated by localgen; DO NOT EDIT.\n\npackage main\n")

	imports := make([]string, 0, len(built)+1)
	for _, name := range built {
		imports = append(imports, `_ "`+modPrefix+name+`"`)
	}

	if len(off) > 0 {
		imports = append(imports, `"patrol/internal/localfeatures"`)
	}

	slices.SortFunc(imports, func(a, c string) int {
		return strings.Compare(strings.TrimPrefix(a, "_ "), strings.TrimPrefix(c, "_ "))
	})

	if len(imports) > 0 {
		b.WriteString("\nimport (\n\t" + strings.Join(imports, "\n\t") + "\n)\n")
	}

	if len(off) > 0 {
		b.WriteString("\nfunc init() {\n")

		for _, name := range slices.Sorted(maps.Keys(off)) {
			b.WriteString("\tlocalfeatures.MarkOff(" + strconv.Quote(name) + ", " + strconv.Quote(off[name]) + ")\n")
		}

		b.WriteString("}\n")
	}

	if src, err := format.Source([]byte(b.String())); err == nil {
		return src
	}

	return []byte(b.String())
}
