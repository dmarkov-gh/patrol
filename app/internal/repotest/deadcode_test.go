package repotest_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/repotest"
)

func TestDeadcodeForeignPaths(t *testing.T) {
	t.Parallel()

	if _, err := exec.LookPath("zsh"); err != nil {
		t.Skip("no zsh")
	}

	script, err := os.ReadFile(repotest.Path("scripts", "deadcode"))
	if err != nil {
		t.Fatal(err)
	}

	const (
		gone  = "/nonexistent/app/lanes/i1/app/"
		plain = "internal/fsevents/callback.go: listed"
		inner = "internal/app/app.go: inner"
		fresh = "features/app/app.go: fresh"
	)

	dir := t.TempDir()

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = root.Close() })

	write := func(name, text string, mode os.FileMode) {
		t.Helper()

		if mkErr := root.MkdirAll(filepath.Dir(name), 0o750); mkErr != nil {
			t.Fatal(mkErr)
		}

		if writeErr := root.WriteFile(name, []byte(text), mode); writeErr != nil {
			t.Fatal(writeErr)
		}
	}

	for _, line := range []string{plain, inner, fresh} {
		file, _, _ := strings.Cut(line, ":")
		write("app/"+file, "", 0o600)
	}

	write("scripts/deadcode", string(script), 0o600)
	write("bin/go", "#!/bin/sh\ncat \"$(dirname \"$0\")/found\"\n", 0o700)

	found := func(prefix string, lines ...string) {
		var out strings.Builder

		for _, line := range lines {
			file, name, _ := strings.Cut(line, ": ")
			out.WriteString(prefix + file + ":7:6: unreachable func: " + name + "\n")
		}

		write("bin/found", out.String(), 0o600)
	}
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "zsh", append([]string{"-f", filepath.Join(dir, "scripts", "deadcode")}, args...)...)
		cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
		out, runErr := cmd.CombinedOutput()

		return string(out), runErr
	}

	write("scripts/deadcode.allow", plain+"\n"+inner+"\n", 0o600)

	for _, prefix := range []string{gone, ""} {
		found(prefix, plain, inner)

		if out, runErr := run(); runErr != nil {
			t.Errorf("listed with prefix %q: %v\n%s", prefix, runErr, out)
		}
	}

	found(gone, plain, inner, fresh)

	out, err := run()
	if err == nil || !strings.Contains(out, fresh) || strings.Contains(out, gone) || strings.Contains(out, inner) {
		t.Errorf("unlisted: err %v, output %q, want only app-relative %q", err, out, fresh)
	}

	if updated, updateErr := run("update"); updateErr != nil {
		t.Fatalf("update: %v\n%s", updateErr, updated)
	}

	got, err := root.ReadFile("scripts/deadcode.allow")
	if err != nil {
		t.Fatal(err)
	}

	if want := fresh + "\n" + inner + "\n" + plain + "\n"; string(got) != want {
		t.Errorf("update wrote %q, want %q", got, want)
	}
}
