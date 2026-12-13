package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/repocfg"
	"patrol/internal/tasks"
)

func reposFixture() *repoSource {
	return &repoSource{
		entries: repocfg.Entries{
			"grp/svc": {Description: "the service", Kind: repocfg.KindWork, Tags: []string{"backend", "go"},
				Depends: []string{"grp/lib"}, Limits: []string{"no push rights"}, Notes: "a note"},
			"grp/lib": {},
			"me/gone": {Kind: repocfg.KindPersonal},
		},
		checkouts: []string{"grp/svc", "grp/lib", "grp/new", "me/dotfiles"},
		config:    repocfg.Config{"grp/svc": {Make: repocfg.Make{Targets: []string{"check"}}}},
	}
}

func listOut(t *testing.T, c ReposListCmd) string {
	t.Helper()

	var out bytes.Buffer
	if err := reposFixture().list(&out, &c); err != nil {
		t.Fatal(err)
	}

	return out.String()
}

func getOut(t *testing.T, src *repoSource, c ReposGetCmd) string {
	t.Helper()

	var out bytes.Buffer
	if err := src.get(&out, &c); err != nil {
		t.Fatalf("get %s: %v", c.Repo, err)
	}

	return out.String()
}

// hasAll reports each of subs that text lacks.
func hasAll(t *testing.T, what, text string, subs ...string) {
	t.Helper()

	for _, s := range subs {
		if !strings.Contains(text, s) {
			t.Errorf("%s lacks %q:\n%s", what, s, text)
		}
	}
}

func TestReposListSummary(t *testing.T) {
	t.Parallel()

	plain := listOut(t, ReposListCmd{})
	lines := map[string]string{}

	for line := range strings.SplitSeq(strings.TrimSpace(plain), "\n") {
		key, _, _ := strings.Cut(line, " ")
		lines[key] = strings.Join(strings.Fields(line), " ")
	}

	for key, want := range map[string]string{"grp/svc": "grp/svc work backend,go the service", "grp/lib": "grp/lib - -",
		"grp/new": "grp/new no entry", "me/gone": "me/gone personal -", "me/dotfiles": "me/dotfiles no entry"} {
		if lines[key] != want {
			t.Errorf("line of %s = %q, want %q in\n%s", key, lines[key], want, plain)
		}
	}

	if strings.Contains(plain, "no push rights") || strings.Contains(plain, "settings") {
		t.Errorf("the summary shows more than key, kind, tags and description:\n%s", plain)
	}
}

const (
	showRepoName = "grp/example"
	showText     = "\n  *.log\n\n  "
)

func showGit(t *testing.T, dir string, args ...string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}

	return strings.TrimSpace(string(out))
}

func showCommit(t *testing.T, dir, name, text string) {
	t.Helper()

	file := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	showGit(t, dir, "add", ".")
	showGit(t, dir, "commit", "-q", "-m", name)
}

// showFixture is a checkout behind its bare origin, which alone has the last .gitignore and a tag.
func showFixture(t *testing.T) (p *paths.Paths, clone, origin string) {
	t.Helper()

	base := t.TempDir()
	seed, origin := filepath.Join(base, "seed"), filepath.Join(base, "origin.git")
	p = &paths.Paths{Repos: filepath.Join(base, "repos")}
	clone = filepath.Join(p.Repos, showRepoName)

	showGit(t, base, "init", "-q", "-b", "main", seed)
	showCommit(t, seed, ".gitignore", "old\n")
	showGit(t, base, "clone", "-q", "--bare", seed, origin)
	showGit(t, base, "clone", "-q", origin, clone)
	showCommit(t, seed, "sub/deep/a.txt", "a\n")
	showCommit(t, seed, ".gitignore", showText)
	showGit(t, seed, "tag", "v1")
	showGit(t, seed, "push", "-q", origin, "main", "v1")

	return p, clone, origin
}

func shown(t *testing.T, p *paths.Paths, spec string) (stdout, stderr string, err error) {
	t.Helper()

	var out, errOut bytes.Buffer

	err = showRepo(t.Context(), p, showRepoName, spec, &out, &errOut)

	return out.String(), errOut.String(), err
}

func TestReposShow(t *testing.T) {
	t.Parallel()

	p, clone, _ := showFixture(t)
	old := showGit(t, clone, "rev-parse", "HEAD")

	if err := os.WriteFile(filepath.Join(clone, ".gitignore"), []byte("dirty\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	showGit(t, clone, "remote", "set-head", "origin", "--delete")

	state := func() string {
		return strings.Join([]string{showGit(t, clone, "rev-parse", "HEAD"), showGit(t, clone, "status", "--porcelain"),
			showGit(t, clone, "for-each-ref", "refs/heads", "refs/tags"), showGit(t, clone, "ls-files", "--stage")}, "\n")
	}
	before := state()

	for spec, want := range map[string]string{
		".gitignore":             showText,
		"origin/HEAD:.gitignore": showText,
		old + ":.gitignore":      "old\n",
		"":                       ".gitignore\nsub/\n",
		".":                      ".gitignore\nsub/\n",
		"sub/":                   "deep/\n",
		"origin/main:sub/deep":   "a.txt\n",
	} {
		out, errOut, err := shown(t, p, spec)
		if err != nil || out != want {
			t.Errorf("show %q = %q, %v, want %q", spec, out, err, want)
		}

		if !strings.HasPrefix(errOut, showRepoName+" ") || strings.Contains(errOut, "stale") {
			t.Errorf("show %q stderr %q", spec, errOut)
		}
	}

	if after := state(); after != before {
		t.Errorf("the checkout changed:\n%s\nwas:\n%s", after, before)
	}

	if got := showGit(t, clone, "symbolic-ref", "refs/remotes/origin/HEAD"); got != "refs/remotes/origin/main" {
		t.Errorf("origin/HEAD = %q", got)
	}
}

func showRefused(t *testing.T, p *paths.Paths, clone string) {
	t.Helper()

	for _, spec := range []string{"nothing", "nothing:.gitignore", "-x:.gitignore", ":.gitignore", "origin/main:nothing"} {
		if out, _, err := shown(t, p, spec); err == nil || out != "" {
			t.Errorf("show %q = %q, %v, want an error", spec, out, err)
		}
	}

	nested := filepath.Join(showRepoName, ".claude", "worktrees", "n")
	showGit(t, clone, "init", "-q", filepath.Join(p.Repos, nested))

	for _, repo := range []string{"../seed", "grp/none", nested} {
		if err := showRepo(t.Context(), p, repo, ".gitignore", io.Discard, io.Discard); !errors.Is(err, paths.ErrNotCheckout) {
			t.Errorf("show of %s: %v", repo, err)
		}
	}
}

func TestReposShowStaleAndErrors(t *testing.T) {
	t.Parallel()

	p, clone, origin := showFixture(t)
	showRefused(t, p, clone)

	if err := os.Rename(origin, origin+".gone"); err != nil {
		t.Fatal(err)
	}

	out, errOut, err := shown(t, p, ".gitignore")
	if err != nil || out != showText || !strings.Contains(errOut, "may be behind origin") || !strings.Contains(errOut, "fetch") {
		t.Errorf("stale show = %q, %q, %v", out, errOut, err)
	}

	if _, _, err := shown(t, p, "nothing"); err == nil || !strings.Contains(err.Error(), " fetch ") {
		t.Errorf("an unknown path without origin: %v", err)
	}
}

func TestReposListFullAndSettings(t *testing.T) {
	t.Parallel()

	full := listOut(t, ReposListCmd{Full: true})
	hasAll(t, "--full", full, "depends:", "- grp/lib", "limits:", "- no push rights", "notes: a note", "registered: false")

	if strings.Contains(full, "settings") {
		t.Errorf("--full shows settings without --settings:\n%s", full)
	}

	merged := listOut(t, ReposListCmd{Settings: true})
	hasAll(t, "--settings", merged, "settings:", "- check")

	if strings.Contains(merged, "no push rights") {
		t.Errorf("--settings alone shows limits:\n%s", merged)
	}
}

func TestReposListJSON(t *testing.T) {
	t.Parallel()

	var views []map[string]any
	if err := json.Unmarshal([]byte(listOut(t, ReposListCmd{Full: true, Settings: true, JSON: true})), &views); err != nil {
		t.Fatal(err)
	}

	for _, v := range views {
		if v["repo"] != "grp/svc" {
			continue
		}

		if v["registered"] != true || v["checkout"] != true || v["notes"] != "a note" || v["settings"] == nil {
			t.Errorf("json view of grp/svc: %v", v)
		}

		return
	}

	t.Errorf("json lacks grp/svc: %v", views)
}

func TestReposGet(t *testing.T) {
	t.Parallel()

	src := reposFixture()

	for _, repo := range []string{"grp/svc", "svc"} {
		got := getOut(t, src, ReposGetCmd{Repo: repo})
		hasAll(t, "get "+repo, got, "repo: grp/svc", "- no push rights")

		if strings.Contains(got, "settings") {
			t.Errorf("get %s shows settings without --settings:\n%s", repo, got)
		}
	}

	hasAll(t, "get --settings --json", getOut(t, src, ReposGetCmd{Repo: "grp/svc", Settings: true, JSON: true}), `"settings"`)
}

func TestReposGetRefuses(t *testing.T) {
	t.Parallel()

	src := reposFixture()

	var out bytes.Buffer

	for _, repo := range []string{"nothing", "e"} {
		if err := src.get(&out, &ReposGetCmd{Repo: repo}); err == nil {
			t.Errorf("get %s succeeded", repo)
		}
	}

	src.checkouts = append(src.checkouts, "other/lib")

	if err := src.get(&out, &ReposGetCmd{Repo: "lib"}); err == nil || !strings.Contains(err.Error(), "grp/lib, other/lib") {
		t.Errorf("an ambiguous suffix: %v", err)
	}
}

func TestReposTagsFromOrigin(t *testing.T) {
	t.Parallel()

	p, clone, origin := showFixture(t)
	seed := filepath.Join(filepath.Dir(origin), "seed")

	for _, tag := range []string{"v1.5.9", "v1.5.10", "v1.10.0"} {
		showGit(t, seed, "tag", tag)
	}

	showGit(t, seed, "tag", "-a", "-m", "x", "v1.2.0")
	showGit(t, seed, "push", "-q", origin, "--tags")

	commit := showGit(t, seed, "rev-parse", "HEAD")
	before := showGit(t, clone, "for-each-ref", "refs/")

	var out bytes.Buffer
	if err := reposTags(t.Context(), p, showRepoName, 4, &out); err != nil {
		t.Fatal(err)
	}

	want := "v1.10.0\t" + commit + "\nv1.5.10\t" + commit + "\nv1.5.9\t" + commit + "\nv1.2.0\t" + commit + "\n"
	if out.String() != want {
		t.Errorf("tags:\n%s\nwant:\n%s", out.String(), want)
	}

	if after := showGit(t, clone, "for-each-ref", "refs/"); after != before {
		t.Errorf("the checkout's refs changed:\n%s\nwas:\n%s", after, before)
	}
}

func TestRemoteTags(t *testing.T) {
	t.Parallel()

	got := remoteTags("a1\trefs/tags/v2\nb2\trefs/tags/v1\nc3\trefs/tags/v1^{}\nwarning\nd4\trefs/heads/x", 5)
	if len(got) != 2 || got[0] != (remoteTag{"v2", "a1"}) || got[1] != (remoteTag{"v1", "c3"}) {
		t.Errorf("tags %v", got)
	}
}

func TestReposTagsFailures(t *testing.T) {
	t.Parallel()

	p, clone, origin := showFixture(t)

	if err := reposTags(t.Context(), p, "grp/none", 5, io.Discard); !errors.Is(err, paths.ErrNotCheckout) {
		t.Errorf("unknown repo: %v", err)
	}

	if err := (&ReposTagsCmd{Repo: showRepoName, N: 0}).Run(nil); !errors.Is(err, errUsage) {
		t.Errorf("N 0: %v", err)
	}

	showGit(t, clone, "remote", "set-url", "origin", origin+"-gone")

	var out bytes.Buffer
	if err := reposTags(t.Context(), p, showRepoName, 5, &out); err == nil || out.Len() != 0 {
		t.Errorf("unreachable origin: %q, %v", out.String(), err)
	}

	showGit(t, clone, "remote", "set-url", "origin", origin)
	showGit(t, filepath.Dir(origin), "init", "-q", "--bare", filepath.Join(filepath.Dir(origin), "empty.git"))
	showGit(t, clone, "remote", "set-url", "origin", filepath.Join(filepath.Dir(origin), "empty.git"))

	out.Reset()

	if err := reposTags(t.Context(), p, showRepoName, 5, &out); err != nil || out.Len() != 0 {
		t.Errorf("no tags: %q, %v", out.String(), err)
	}
}

func TestReposGetMergeMethod(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name   string
		repo   string
		merge  func(string) (string, bool, error)
		want   string
		absent bool
	}{
		{"a value", "grp/svc", func(string) (string, bool, error) { return "ff", true, nil }, "merge_method: ff", false},
		{"an api error", "grp/svc", func(string) (string, bool, error) { return "", true, errForbidden }, "merge_method: unknown", false},
		{"an empty reply", "grp/svc", func(string) (string, bool, error) { return "", true, nil }, "merge_method: unknown", false},
		{"another host", "grp/svc", func(string) (string, bool, error) { return "", false, nil }, "", true},
		{"no checkout", "me/gone", func(string) (string, bool, error) {
			t.Error("asked for a repo with no checkout")

			return "ff", true, nil
		}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			src := reposFixture()
			src.merge = tc.merge

			for _, asJSON := range []bool{false, true} {
				got := getOut(t, src, ReposGetCmd{Repo: tc.repo, JSON: asJSON})

				switch {
				case tc.absent && strings.Contains(got, "merge_method"):
					t.Errorf("json %v: a merge_method for %s:\n%s", asJSON, tc.name, got)
				case !tc.absent && !strings.Contains(strings.ReplaceAll(got, `": "`, ": "), tc.want[len("merge_method: "):]):
					t.Errorf("json %v: no %q in:\n%s", asJSON, tc.want, got)
				}
			}
		})
	}
}

var errForbidden = errors.New("403")

func TestReposSetChecks(t *testing.T) {
	t.Parallel()

	local := filepath.Join(t.TempDir(), "local")
	tk := tasks.New(&paths.Paths{Local: local}, nil, nil, nil, nil)

	if _, err := tk.InitLocal(t.Context()); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(local, repocfg.EntriesFile)

	if err := os.WriteFile(file, []byte("# note\ngrp/a:\n  checks: [old]\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := setRepoChecks(t.Context(), tk, local, "grp/a", []string{"lint"}); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(got), "- lint") || !strings.Contains(string(got), "# note") {
		t.Fatalf("file = %q, %v", got, err)
	}

	subject, err := proc.Git(t.Context(), local, "log", "-1", "--format=%s")
	if err != nil || subject != "Update "+repocfg.EntriesFile {
		t.Errorf("subject = %q, %v", subject, err)
	}

	if err = setRepoChecks(t.Context(), tk, local, "grp/a", []string{"bad target"}); err == nil {
		t.Fatal("bad check accepted")
	}

	if again, _ := os.ReadFile(file); !bytes.Equal(again, got) {
		t.Errorf("file changed on refusal: %q", again)
	}
}
