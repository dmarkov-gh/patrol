package proc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAllowedKeyTools(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		key, value string
		want       bool
	}{
		{"remote.pushdefault", "origin", true},
		{"extensions.partialclone", "origin", true},
		{"lfs.repositoryformatversion", "0", true},
		{"remote.origin.promisor", "true", true},
		{"remote.origin.partialclonefilter", "blob:none", true},
		{"remote.origin.glab-resolved-base", "main", true},
		{"remote.origin.glab-resolved-head", "feature", true},
		{"remote.origin.glab-resolved-x", "main", false},
		{"remote.origin.proxycommand", "sh -c x", false},
		{"branch.x.pushremote", "origin", true},
		{"branch.x.vscode-merge-base", "origin/main", true},
		{"filter.lfs.clean", "git-lfs clean -- %f", true},
		{"filter.lfs.smudge", "git-lfs smudge -- %f", true},
		{"filter.lfs.process", "git-lfs filter-process", true},
		{"filter.lfs.required", "true", true},
		{"filter.lfs.clean", "sh -c x", false},
		{"filter.lfs.process", "sh -c x", false},
		{"lfs.customtransfer.x.path", "/x", false},
		{"lfs.url", "http://x", false},
	} {
		if got := allowedKey(tc.key, tc.value); got != tc.want {
			t.Errorf("allowedKey(%q, %q) = %v, want %v", tc.key, tc.value, got, tc.want)
		}
	}
}

func linkedWorktree(t *testing.T) (repo, wt string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")

	repo, _ = gitRepo(t)
	wt = filepath.Join(t.TempDir(), "wt")

	if out, err := rawGit(t, repo, "worktree", "add", "-q", "-b", "b", wt).CombinedOutput(); err != nil {
		t.Fatalf("worktree add: %v: %s", err, out)
	}

	return repo, wt
}

func TestCheckCommonDir(t *testing.T) { //nolint:paralleltest // Setenv
	repo, wt := linkedWorktree(t)
	common := filepath.Join(repo, ".git")

	if err := CheckCommonDir(t.Context(), wt, common); err != nil {
		t.Fatalf("untouched worktree: %v", err)
	}

	other, _ := gitRepo(t)
	cd := filepath.Join(common, "worktrees", "wt", "commondir")

	if err := os.WriteFile(cd, []byte(filepath.Join(other, ".git")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CheckCommonDir(t.Context(), wt, common); err == nil || !strings.Contains(err.Error(), "common dir") {
		t.Errorf("redirected commondir: err = %v, want refusal", err)
	}
}

func TestCheckCommonDirRedirectedGitFile(t *testing.T) { //nolint:paralleltest // Setenv
	repo, wt := linkedWorktree(t)

	fake := t.TempDir()
	fakeGitdir := filepath.Join(fake, "gitdir")
	fakeCommon := filepath.Join(fake, "common")

	other, _ := gitRepo(t)
	if err := os.CopyFS(fakeCommon, os.DirFS(filepath.Join(other, ".git"))); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(fakeGitdir, 0o750); err != nil {
		t.Fatal(err)
	}

	for name, body := range map[string]string{"commondir": fakeCommon + "\n", "HEAD": "ref: refs/heads/master\n"} {
		if err := os.WriteFile(filepath.Join(fakeGitdir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: "+fakeGitdir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CheckCommonDir(t.Context(), wt, filepath.Join(repo, ".git")); err == nil {
		t.Error("redirected .git file passed")
	}
}
