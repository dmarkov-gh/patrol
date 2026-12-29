package sandboxset

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"patrol/internal/confine"
)

func TestBox(t *testing.T) {
	dir := t.TempDir()
	home, root, second := filepath.Join(dir, "home"), filepath.Join(dir, "root"), filepath.Join(dir, "second")
	t.Setenv("HOME", home)

	write(t, filepath.Join(home, ".claude", "settings.json"),
		`{"permissions":{"deny":["Read(~/.netrc-x)","Edit(~/open)","Bash(rm *)"]},"sandbox":{"filesystem":{"denyRead":["~/deny-home","/abs/deny"]}}}`)
	write(t, filepath.Join(root, ".claude", "settings.json"),
		`{"permissions":{"deny":["Read(//etc/secret/**)","Read(/anchored)","Read(*.pem)","Read(~/keys/*.key)"]}}`)
	write(t, filepath.Join(root, "local", "claude", "worker.json"), `{"sandbox":{"filesystem":{"denyRead":["./rel"]}}}`)
	write(t, filepath.Join(second, "settings.json"), `{"permissions":{"deny":["Read(/own/**)"]}}`)

	box, err := Box(root, []string{second})
	if err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]bool{
		filepath.Join(root, ".run", "patrol.db"):                   true,
		filepath.Join(root, "local", "repos.md"):                   true,
		filepath.Join(root, "anchored"):                            true,
		filepath.Join(root, "rel", "x"):                            true,
		filepath.Join(root, "a", "b", "x.pem"):                     true,
		filepath.Join(root, "config.yml"):                          false,
		filepath.Join(root, ".claude", "settings.json"):            false,
		filepath.Join(root, "_work", "issues", "x.go"):             false,
		filepath.Join(home, ".netrc-x"):                            true,
		filepath.Join(home, "deny-home", "x"):                      true,
		filepath.Join(home, "open"):                                false,
		filepath.Join(home, "keys", "a.key"):                       true,
		filepath.Join(home, "keys", "a.txt"):                       false,
		filepath.Join(home, ".ssh", "id"):                          true,
		filepath.Join(home, ".claude", "projects", "x"):            true,
		filepath.Join(home, ".claude.json"):                        true,
		filepath.Join(home, ".claude.json.backup"):                 true,
		filepath.Join(home, ".local", "state", "patrol", "a.sock"): true,
		filepath.Join(second, "x"):                                 true,
		"/etc/secret/x":                                            true,
		"/abs/deny/x":                                              true,
		"/etc/hosts":                                               false,
	} {
		if got := boxDenies(box, path); got != want {
			t.Errorf("%s denied %t, want %t", path, got, want)
		}
	}

	write(t, filepath.Join(second, "settings.local.json"), `{`)

	if _, err = Box(root, []string{second}); err == nil {
		t.Error("a broken settings file gave a box")
	}

	if err = os.Remove(filepath.Join(second, "settings.local.json")); err != nil {
		t.Fatal(err)
	}

	if _, err = Box(filepath.Join(dir, "bare"), nil); err != nil {
		t.Errorf("a root without settings: %v", err)
	}
}

func boxDenies(b *confine.Box, path string) bool {
	return slices.ContainsFunc(b.Deny, func(d string) bool { return path == d || strings.HasPrefix(path, d+"/") }) ||
		slices.ContainsFunc(b.DenyExpr, func(e string) bool { return regexp.MustCompile(e).MatchString(path) })
}
