package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"patrol/internal/preview"
	"patrol/internal/version"
)

// fixtureSibling builds a stub at root's fixture binary, stamped with the returned commit.
func fixtureSibling(t *testing.T, root string) string {
	t.Helper()

	putFile(t, root+"/go.mod", "module fixture\n\ngo 1.27\n")
	putFile(t, root+"/main.go", "package main\n\nfunc main() {}\n")
	gitIn(t, root, "init", "-q")
	gitIn(t, root, "add", "-A")
	gitIn(t, root, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "base")

	buildFixture(t, root, "-buildvcs=true")

	rev, err := version.FileBase(preview.FixtureBin(root))
	if err != nil || rev == "" {
		t.Fatalf("sibling commit %q: %v", rev, err)
	}

	return rev
}

func buildFixture(t *testing.T, root, vcs string) {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "go", "build", vcs, "-o", preview.FixtureBin(root), ".")
	cmd.Dir = root

	cmd.Env = append(os.Environ(), "GOWORK=off")

	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
}

func TestExecPreview(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	args := []string{"preview", "--beside", "--keep"}

	var ran []string

	run := func(bin string, argv, env []string) error {
		ran = append([]string{bin}, argv...)

		if !slices.Equal(env, os.Environ()) {
			return fmt.Errorf("env %q", env)
		}

		return nil
	}

	bin := preview.FixtureBin(root)

	var out strings.Builder

	refused := func(build, named string, stale io.Writer) {
		t.Helper()

		err := execPreview(root, build, args, stale, run)
		if !errors.Is(err, errFixtureBin) || !strings.Contains(err.Error(), named) || ran != nil || out.Len() != 0 {
			t.Fatalf("build %q: %v, ran %q, wrote %q", build, err, ran, out.String())
		}
	}

	refused("abc", bin, nil)
	refused("abc", bin, &out)

	rev := fixtureSibling(t, root)

	refused("abc", rev, nil)
	refused("", rev, nil)
	refused("", rev, &out)

	want := append([]string{bin, bin}, args...)

	noErr(t, execPreview(root, rev, args, nil, run))

	if !slices.Equal(ran, want) {
		t.Errorf("ran %q, want %q", ran, want)
	}

	ran = nil

	noErr(t, execPreview(root, rev, args, &out, run))

	if !slices.Equal(ran, want) || out.Len() != 0 {
		t.Errorf("matching commit: ran %q, wrote %q", ran, out.String())
	}

	ran = nil

	noErr(t, execPreview(root, "abc", args, &out, run))

	line := out.String()
	if !slices.Equal(ran, want) || strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") ||
		!strings.Contains(line, "abc") || !strings.Contains(line, rev) {
		t.Errorf("stale binary: ran %q, wrote %q", ran, line)
	}

	ran = nil

	out.Reset()
	buildFixture(t, root, "-buildvcs=false")

	refused("abc", bin, nil)
	refused("abc", bin, &out)
}
