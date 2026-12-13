package issueflow

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/tracker"
)

// commitPull commits the index of root as a pull request on main and leaves main where it was.
func commitPull(t *testing.T, root string) *tracker.Pull {
	t.Helper()

	base := git(t, root, "rev-parse", mainBranch)
	head := git(t, root, "commit-tree", git(t, root, "write-tree"), "-p", base, "-m", "a pull request")

	git(t, root, "read-tree", base)

	return &tracker.Pull{Number: pullNumber, Base: base, Head: head}
}

// entry stages name with mode and text in the index of root alone, the checkout left as it is.
func entry(t *testing.T, root, mode, name, text string) {
	t.Helper()

	blob := filepath.Join(t.TempDir(), "blob")
	put(t, blob, text)

	sha := git(t, root, "hash-object", "-w", "--no-filters", blob)
	if mode == modeGitlink {
		sha = git(t, root, "rev-parse", mainBranch)
	}

	git(t, root, "update-index", "--add", "--cacheinfo", mode+","+sha+","+name)
}

func TestRefusedPull(t *testing.T) {
	t.Parallel()

	const file = "100644"

	for name, c := range map[string]struct {
		mode, path string
		live       string // a file the root checkout holds untracked
		want       string
	}{
		"an ordinary change":        {mode: file, path: "docs/new.md"},
		"a change of main's file":   {mode: file, path: "docs/a.md"},
		"a symlink":                 {mode: modeLink, path: "docs/link", want: "`docs/link`"},
		"a submodule":               {mode: modeGitlink, path: "docs/sub", want: "`docs/sub`"},
		"git attributes":            {mode: file, path: "docs/.gitattributes", want: "`docs/.gitattributes`"},
		"a path main ignores":       {mode: file, path: "_work/x.md", want: "`_work/x.md`"},
		"an untracked file":         {mode: file, path: "notes/x.md", live: "notes/x.md", want: "`notes`"},
		"a name of another case":    {mode: file, path: "docs/A.md", want: "`docs/A.md`"},
		"a folder of another case":  {mode: file, path: "Docs/b.md", want: "`Docs`"},
		"a path of a control char":  {mode: file, path: "docs/a\x1b.md", want: "`\"docs/a\\x1b.md\"`"},
		"a change over the maximum": {mode: file, path: "docs/big.md", want: "bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, _, root := newRunner(t)

			text := "new\n"
			if c.want == "bytes" {
				text = strings.Repeat("a long line of text\n", maxPullDiff/10)
			}

			entry(t, root, c.mode, c.path, text)

			p := commitPull(t, root)

			if c.live != "" {
				put(t, filepath.Join(root, c.live), "live\n")
			}

			got, err := r.refusedPull(t.Context(), p)
			noErr(t, err)

			if (got == "") != (c.want == "") || !strings.Contains(got, c.want) {
				t.Errorf("refused %q, want it to name %q", got, c.want)
			}
		})
	}
}

func TestPullGroups(t *testing.T) {
	t.Parallel()

	r, _, root := newRunner(t)
	files := map[string]string{
		".claude/agents/old.md": "an agent with a text long enough to be found as a rename\n",
		"scripts/gone":          "#!/bin/sh\n",
		"docs/moved.md":         "a page with a text long enough to be found as a rename\n",
	}

	for name, text := range files {
		put(t, filepath.Join(root, name), text)
	}

	git(t, root, "add", "-A")
	git(t, root, "commit", "-q", "-m", "files")

	for _, name := range slices.Collect(maps.Keys(files)) {
		git(t, root, "update-index", "--force-remove", name)
	}

	const file = "100644"

	entry(t, root, file, "docs/old.md", files[".claude/agents/old.md"])
	entry(t, root, file, ".github/moved.md", files["docs/moved.md"])
	entry(t, root, file, "deploy/Makefile", "all:\n")
	entry(t, root, file, "app/go.mod", "module x\n")
	entry(t, root, file, "docs/plain.md", "plain\n")
	entry(t, root, file, "docs/image.bin", "\x00\x01")

	list, err := r.pullFiles(t.Context(), commitPull(t, root))
	noErr(t, err)

	groups, rest := pullGroups(list)

	got := map[string][]string{}

	for _, g := range groups {
		for _, f := range g.files {
			got[g.head] = append(got[g.head], f.path)
		}
	}

	want := map[string][]string{
		"Agent, script and CI files": {".claude/agents/old.md", ".github/moved.md", "deploy/Makefile", "scripts/gone"},
		"Build and dependency files": {"app/go.mod"},
		"Binary files":               {"docs/image.bin"},
	}

	if !maps.EqualFunc(got, want, slices.Equal) || rest != 3 {
		t.Errorf("groups %v and %d others, want %v and 3", got, rest, want)
	}

	if _, err = os.Stat(filepath.Join(root, "deploy")); err == nil {
		t.Error("a file of the pull request stands in the checkout")
	}
}
