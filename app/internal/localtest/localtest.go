// Package localtest runs the tests of a local feature's draft on a worktree's code and the checks of its live files on
// the root's, in a throwaway workspace.
package localtest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	featuresDir = "features"
	modPrefix   = "local/features/"
	dirPerm     = 0o750
	filePerm    = 0o600
	goExt       = ".go"
	linterName  = "golangci-lint"
	goWord      = "go" // the command and the go line of a go.mod
	testWord    = "test"
	noCache     = "-count=1"
	everyPkg    = "./..."
)

// ErrFindings is a feature Check found faults in.
var ErrFindings = errors.New("the checks failed")

// ErrNoGoFiles is a feature with no .go file in the live local/ nor in the proposed files.
var ErrNoGoFiles = errors.New("the feature has no .go file")

// ErrNoGoMod is a feature whose merged files lack a go.mod of module local/features/NAME.
var ErrNoGoMod = errors.New("the feature has no go.mod of module " + modPrefix + "NAME")

// ExitError is a test binary that ran and failed.
type ExitError struct{ Code int }

func (e *ExitError) Error() string { return "tests exited with code " + strconv.Itoa(e.Code) }

// copyTree copies the regular files of src but those under ui/ and .git into dst, noting each .go file's slash path in goFiles.
func copyTree(src, dst *os.Root, goFiles map[string]bool) error {
	err := fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil || p == ".":
			return err
		case d.IsDir() && (p == "ui" || p == ".git"):
			return fs.SkipDir
		case d.IsDir():
			return dst.MkdirAll(p, dirPerm)
		case !d.Type().IsRegular():
			return nil
		}

		if path.Ext(p) == goExt {
			goFiles[p] = true
		}

		return copyFile(src, dst, p)
	})
	if err != nil {
		return fmt.Errorf("walk: %w", err)
	}

	return nil
}

func copyFile(src, dst *os.Root, p string) error {
	b, err := src.ReadFile(p)
	if err != nil {
		return fmt.Errorf("read %s: %w", p, err)
	}

	if err = dst.WriteFile(p, b, filePerm); err != nil {
		return fmt.Errorf("write %s: %w", p, err)
	}

	return nil
}

// merge copies the files of the feature dir live, then those of proposedLocal/features/name over them, into dst; it
// returns the number of .go files.
func merge(dst, live, proposedLocal, name string) (int, error) {
	if err := os.MkdirAll(dst, dirPerm); err != nil {
		return 0, fmt.Errorf("make %s: %w", dst, err)
	}

	out, err := os.OpenRoot(dst)
	if err != nil {
		return 0, fmt.Errorf("open %s: %w", dst, err)
	}

	defer out.Close()

	goFiles := map[string]bool{}

	for _, dir := range []string{live, filepath.Join(proposedLocal, featuresDir, name)} {
		if err := copyFrom(dir, out, goFiles); err != nil {
			return 0, err
		}
	}

	return len(goFiles), nil
}

// copyFrom copies the feature dir src into out; a missing src copies nothing.
func copyFrom(src string, out *os.Root, goFiles map[string]bool) error {
	in, err := os.OpenRoot(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	if err != nil {
		return fmt.Errorf("open %s: %w", src, err)
	}

	defer in.Close()

	if err = copyTree(in, out, goFiles); err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}

	return nil
}

// checkModule refuses a merged feature whose go.mod is missing or names a module other than local/features/name.
func checkModule(dir, name string) error {
	data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return fmt.Errorf("%w: %s", ErrNoGoMod, name)
	}

	for line := range strings.SplitSeq(string(data), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "module" && strings.Trim(f[1], "\"`") == modPrefix+name {
			return nil
		}
	}

	return fmt.Errorf("%w: %s", ErrNoGoMod, name)
}

// writeWork writes the go.work that uses lane's app and the merged feature dir.
func writeWork(file, app, feature string) error {
	body := "go " + goVersion(app) + "\n\nuse (\n\t" + strconv.Quote(app) + "\n\t" + strconv.Quote(feature) + "\n)\n"

	if err := os.WriteFile(file, []byte(body), filePerm); err != nil {
		return fmt.Errorf("write %s: %w", file, err)
	}

	return nil
}

// goVersion is the go line of app's go.mod.
func goVersion(app string) string {
	data, _ := os.ReadFile(filepath.Join(app, "go.mod"))

	for line := range strings.SplitSeq(string(data), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == goWord {
			return f[1]
		}
	}

	return "1.27"
}

// Run tests local feature name on lane's code, its files those of the dir live under those of
// proposedLocal/features/name, as a module beside lane's app in a throwaway go.work; run narrows them like -run.
func Run(ctx context.Context, lane, live, proposedLocal, name, run string, out io.Writer) error {
	tmp, err := os.MkdirTemp("", "localtest-")
	if err != nil {
		return fmt.Errorf("make temp dir: %w", err)
	}

	defer os.RemoveAll(tmp)

	dir := filepath.Join(tmp, "feature")

	goFiles, err := merge(dir, live, proposedLocal, name)
	if err != nil {
		return err
	}

	if goFiles == 0 {
		return fmt.Errorf("%w: %s", ErrNoGoFiles, name)
	}

	if cerr := checkModule(dir, name); cerr != nil {
		return cerr
	}

	work := filepath.Join(tmp, "go.work")
	if werr := writeWork(work, filepath.Join(lane, "app"), dir); werr != nil {
		return werr
	}

	args := []string{testWord, noCache, "-trimpath", "-vet=off", "-v"}
	if run != "" {
		args = append(args, "-run", run)
	}

	test := exec.CommandContext(ctx, goWord, append(args, everyPkg)...)
	test.Dir = dir
	test.Env = append(os.Environ(), "GOWORK="+work, "PWD="+dir)
	test.Stdout, test.Stderr = out, out

	err = test.Run()

	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		return &ExitError{Code: ee.ExitCode()}
	}

	if err != nil {
		return fmt.Errorf("run tests of %s: %w", name, err)
	}

	return nil
}

// Check vets, tests and lints the files in dir of local feature name beside root's app, with the golangci-lint that
// root's tools/go.mod pins.
func Check(ctx context.Context, root, dir, name string, out io.Writer) error {
	target, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("the files of %s in %s: %w", name, dir, err)
	}

	if merr := checkModule(target, name); merr != nil {
		return merr
	}

	tmp, err := os.MkdirTemp("", "featurecheck-")
	if err != nil {
		return fmt.Errorf("make temp dir: %w", err)
	}

	defer os.RemoveAll(tmp)

	linter := filepath.Join(tmp, linterName)
	tools := filepath.Join(root, "tools")

	const linterPkg = "github.com/golangci/golangci-lint/v2/cmd/golangci-lint"

	if err = attached(ctx, out, tools, "off", goWord, "build", "-o", linter, linterPkg); err != nil {
		return fmt.Errorf("build %s: %w", linterName, err)
	}

	return check(ctx, root, target, name, linter, out)
}

// check runs vet, the tests and linter on the module in dir in a throwaway go.work, each whatever the others found.
func check(ctx context.Context, root, dir, name, linter string, out io.Writer) error {
	tmp, err := os.MkdirTemp("", "featurecheck-")
	if err != nil {
		return fmt.Errorf("make temp dir: %w", err)
	}

	defer os.RemoveAll(tmp)

	app, work := filepath.Join(root, "app"), filepath.Join(tmp, "go.work")
	if werr := writeWork(work, app, dir); werr != nil {
		return werr
	}

	var failed []string

	for _, c := range []struct {
		what string
		argv []string
	}{
		{"go vet", []string{goWord, "vet", everyPkg}},
		{"go test", []string{goWord, testWord, noCache, everyPkg}},
		{linterName, []string{linter, "run", "--config", filepath.Join(app, ".golangci.yml"), "--path-mode=abs", everyPkg}},
	} {
		if err = attached(ctx, out, dir, work, c.argv[0], c.argv[1:]...); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", c.what, err))
		}
	}

	if len(failed) > 0 {
		return fmt.Errorf("%w in %s: %s", ErrFindings, name, strings.Join(failed, "; "))
	}

	return nil
}

// attached runs a command in dir under the go.work work, its stdout and stderr to out.
func attached(ctx context.Context, out io.Writer, dir, work, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK="+work, "PWD="+dir, "GOFLAGS=-trimpath")
	cmd.Stdout, cmd.Stderr = out, out

	return cmd.Run() //nolint:wrapcheck // the callers name the command
}
