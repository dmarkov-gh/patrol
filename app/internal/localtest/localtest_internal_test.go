package localtest

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, body string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(body), filePerm); err != nil {
		t.Fatal(err)
	}
}

func TestMerge(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	live, prop, dst := filepath.Join(dir, "live"), filepath.Join(dir, "prop"), filepath.Join(dir, "copy")

	write(t, filepath.Join(live, "a.go"), "live a")
	write(t, filepath.Join(live, "b.go"), "live b")
	write(t, filepath.Join(live, "ui", "x.go"), "ui")
	write(t, filepath.Join(prop, "features", "f", "a.go"), "prop a")
	write(t, filepath.Join(prop, "features", "f", "testdata", "d.txt"), "data")

	n, err := merge(dst, live, prop, "f")
	if err != nil {
		t.Fatal(err)
	}

	if n != 2 {
		t.Fatalf("go files: %d", n)
	}

	if b, _ := os.ReadFile(filepath.Join(dst, "a.go")); string(b) != "prop a" {
		t.Errorf("a.go = %q, want the proposed one", b)
	}

	if _, err = os.Stat(filepath.Join(dst, "testdata", "d.txt")); err != nil {
		t.Errorf("testdata not copied: %v", err)
	}

	if _, err = os.Stat(filepath.Join(dst, "ui")); err == nil {
		t.Error("ui/ copied")
	}
}

func TestRunNoFiles(t *testing.T) {
	t.Parallel()

	err := Run(t.Context(), t.TempDir(), t.TempDir(), t.TempDir(), "f", "", &bytes.Buffer{})
	if !errors.Is(err, ErrNoGoFiles) {
		t.Fatalf("got %v, want ErrNoGoFiles", err)
	}
}

func TestRunNeedsModule(t *testing.T) {
	t.Parallel()

	live := t.TempDir()
	write(t, filepath.Join(live, "f", "f.go"), "package f\n")
	write(t, filepath.Join(live, "g", "g.go"), "package g\n")
	write(t, filepath.Join(live, "g", "go.mod"), "module patrol/g\n\ngo 1.27\n")

	for _, name := range []string{"f", "g"} {
		if err := Run(t.Context(), t.TempDir(), filepath.Join(live, name), t.TempDir(), name, "", &bytes.Buffer{}); !errors.Is(err, ErrNoGoMod) {
			t.Errorf("%s: got %v, want ErrNoGoMod", name, err)
		}
	}
}

// feature is a checkout with a stub sdk and the dir, of another base name, of a sound feature f whose test needs X = 1.
func feature(t *testing.T) (root, dir string) {
	t.Helper()

	root, dir = t.TempDir(), filepath.Join(t.TempDir(), "any")
	write(t, filepath.Join(root, "app", "go.mod"), "module patrol\n\ngo 1.27\n")
	write(t, filepath.Join(root, "app", "sdk", "sdk.go"), "package sdk\n\nvar V = 1\n")
	write(t, filepath.Join(dir, "go.mod"), "module local/features/f\n\ngo 1.27\n")
	write(t, filepath.Join(dir, "f.go"), "package f\n\nimport \"patrol/sdk\"\n\nvar X = sdk.V\n")
	write(t, filepath.Join(dir, "f_test.go"),
		"package f\n\nimport \"testing\"\n\nfunc TestX(t *testing.T) {\n\tif X != 1 {\n\t\tt.Fatal(X)\n\t}\n}\n")

	return root, dir
}

func TestCheck(t *testing.T) {
	t.Parallel()

	root, dir := feature(t)

	// linter is a stub that notes its go.work and arguments in the file at path+".out" and exits with code.
	linter := func(code string) string {
		path := filepath.Join(t.TempDir(), "lint")
		write(t, path, "#!/bin/sh\n{ cat \"$GOWORK\"; echo \"$@\"; } > \"$0.out\"\nexit "+code+"\n")

		if err := os.Chmod(path, 0o700); err != nil {
			t.Fatal(err)
		}

		return path
	}

	sound := linter("0")
	if err := check(t.Context(), root, dir, "f", sound, &bytes.Buffer{}); err != nil {
		t.Errorf("a sound feature: %v", err)
	}

	ran, _ := os.ReadFile(sound + ".out")
	for _, want := range []string{filepath.Join(root, "app") + `"`, dir + `"`, "--config " + filepath.Join(root, "app", ".golangci.yml")} {
		if !strings.Contains(string(ran), want) {
			t.Errorf("the linter got %q, want %s", ran, want)
		}
	}

	if err := check(t.Context(), root, dir, "f", linter("1"), &bytes.Buffer{}); !errors.Is(err, ErrFindings) || strings.Contains(err.Error(), "go ") {
		t.Errorf("a linter finding: %v, want it alone", err)
	}

	// go test's own vet does not look for a self-assignment.
	write(t, filepath.Join(dir, "f.go"), "package f\n\nvar X = 2\n\nfunc F(n int) int {\n\tn = n\n\n\treturn n\n}\n")

	last := linter("0")

	var out bytes.Buffer

	err := check(t.Context(), root, dir, "f", last, &out)
	if !strings.Contains(out.String(), "--- FAIL: TestX") {
		t.Errorf("the output of the checks: %q", out.String())
	}

	if !errors.Is(err, ErrFindings) || !strings.Contains(err.Error(), "go vet") || !strings.Contains(err.Error(), "go test") {
		t.Errorf("a vet finding and a failing test: %v", err)
	}

	if _, err = os.Stat(last + ".out"); err != nil {
		t.Errorf("no lint after a failing test: %v", err)
	}

	gone := filepath.Join(t.TempDir(), "gone")
	if err = Check(t.Context(), root, gone, "f", &out); err == nil || !strings.Contains(err.Error(), gone) {
		t.Errorf("a missing dir: %v", err)
	}

	if err = Check(t.Context(), root, dir, "g", &out); !errors.Is(err, ErrNoGoMod) {
		t.Errorf("another feature's module: %v", err)
	}
}

func TestRunWorkspace(t *testing.T) {
	t.Parallel()

	lane, live := feature(t)

	if err := Run(t.Context(), lane, live, t.TempDir(), "f", "", &bytes.Buffer{}); err != nil {
		t.Fatalf("passing tests: %v", err)
	}

	prop := t.TempDir()
	write(t, filepath.Join(prop, "features", "f", "f.go"), "package f\n\nvar X = 2\n")

	var (
		ee  *ExitError
		out bytes.Buffer
	)

	if err := Run(t.Context(), lane, live, prop, "f", "", &out); !errors.As(err, &ee) || ee.Code == 0 {
		t.Errorf("failing tests: got %v, want an ExitError", err)
	}

	if !strings.Contains(out.String(), "--- FAIL: TestX") {
		t.Errorf("the output of the tests: %q", out.String())
	}
}
