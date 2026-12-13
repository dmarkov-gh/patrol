package perm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeny(t *testing.T) {
	t.Parallel()

	home, cwd, anchor := "/h", "/w/repo", "/w/root/bin"
	src := []Source{
		{Name: "worker", Anchor: anchor, Data: []byte(`{"permissions":{"deny":[
			"Edit(**/Makefile)", "Edit(*.mk)", "Edit(/x/**)", "Edit(//etc/hosts)", "Edit(~/.claude/**)",
			"Edit(src/**)", "Edit(docs/api/**)", "Write(/nope)", "Bash(rm *)"]}}`)},
		{Name: "broken", Data: []byte(`{`)},
	}

	rs := Compile(src, cwd, home)

	for path, want := range map[string]string{
		"/w/repo/Makefile":         "Edit(**/Makefile)",
		"/w/repo/a/b/Makefile":     "Edit(**/Makefile)",
		"/w/repo/a/rules.mk":       "Edit(*.mk)",
		"/w/root/bin/x/y":          "Edit(/x/**)",
		"/etc/hosts":               "Edit(//etc/hosts)",
		"/h/.claude/settings.json": "Edit(~/.claude/**)",
		"/w/repo/deep/src/a.go":    "Edit(src/**)",
		"/w/repo/docs/api/a.md":    "Edit(docs/api/**)",
		"/w/repo/x/docs/api/a.md":  "",
		"/w/repo/main.go":          "",
		"/nope":                    "",
		"/w/repo/Makefile.go":      "",
	} {
		r, ok := rs.Deny(path)
		if got := map[bool]string{true: r.Pattern}[ok]; got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
}

func TestDenyFollowsSymlinks(t *testing.T) {
	t.Parallel()

	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	if err = os.MkdirAll(filepath.Join(root, "locked"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err = os.Symlink(filepath.Join(root, "locked"), filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}

	rs := Compile([]Source{{Name: "s", Anchor: root, Data: []byte(`{"permissions":{"deny":["Edit(/locked/**)"]}}`)}}, root, "/h")

	if _, ok := rs.Deny(filepath.Join(root, "link", "new.txt")); !ok {
		t.Fatal("a write through a symlink into a denied dir passed")
	}
}
