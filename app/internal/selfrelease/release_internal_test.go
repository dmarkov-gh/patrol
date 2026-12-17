package selfrelease

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"patrol/internal/journal"
	"patrol/internal/proc"
)

type fixture struct {
	t      *testing.T
	root   string
	origin string
	kinds  []string
	runs   []Run
	names  error
	// textNames answers the names check of a description, names that of a commit.
	textNames error
	hits      []string
	sign      bool
	landed    []Landed
}

// ctx is the test's context with no user git config, and commit signing through a missing gpg when sign is set.
func (f *fixture) ctx() context.Context {
	return proc.WithGitEnv(f.t.Context(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull, "GIT_CONFIG_COUNT=4", "GIT_CONFIG_KEY_0=commit.gpgsign",
		"GIT_CONFIG_VALUE_0="+strconv.FormatBool(f.sign), "GIT_CONFIG_KEY_1=user.name", "GIT_CONFIG_VALUE_1=t",
		"GIT_CONFIG_KEY_2=user.email", "GIT_CONFIG_VALUE_2=t@t", "GIT_CONFIG_KEY_3=gpg.program", "GIT_CONFIG_VALUE_3=/nonexistent/gpg")
}

// newFixture is a checkout on main with a bare origin; tagged makes "base" v1.0.0 on both.
func newFixture(t *testing.T, tagged bool) *fixture {
	t.Helper()

	dir := t.TempDir()
	f := &fixture{t: t, root: filepath.Join(dir, "root"), origin: filepath.Join(dir, "origin.git")}

	f.git(dir, "init", "-q", "--bare", "-b", "main", f.origin)
	f.git(dir, "init", "-q", "-b", "main", f.root)
	f.git(f.root, "remote", "add", "origin", f.origin)
	f.commit("base", "a.txt")

	if tagged {
		f.git(f.root, "tag", "v1.0.0")
		f.git(f.root, "push", "-q", "origin", "main", "v1.0.0")
	}

	return f
}

func (f *fixture) git(dir string, args ...string) string {
	f.t.Helper()

	out, err := proc.Git(f.ctx(), dir, args...)
	if err != nil {
		f.t.Fatal(err)
	}

	return out
}

// commit writes file with subject as its content and commits it; it returns the sha.
func (f *fixture) commit(subject, file string) string {
	f.t.Helper()

	if err := os.WriteFile(filepath.Join(f.root, file), []byte(subject+"\n"), 0o600); err != nil {
		f.t.Fatal(err)
	}

	f.git(f.root, "add", file)
	f.git(f.root, "commit", "-q", "-m", subject)

	return f.git(f.root, "rev-parse", "HEAD")
}

func (f *fixture) releaser() *Releaser {
	return &Releaser{
		Root: f.root,
		Names: func(_ context.Context, mode, _ string) error {
			if mode == "text" {
				return f.textNames
			}

			return f.names
		},
		Secrets: func(context.Context, string) ([]string, error) { return f.hits, nil },
		Landed: func(ctx context.Context, span string) ([]Landed, error) {
			return InSpan(ctx, f.root, span, f.landed)
		},
		Journal: func(_ context.Context, e *journal.Event) {
			var run Run
			if err := json.Unmarshal(e.Payload, &run); err != nil {
				f.t.Error(err)
			}

			f.kinds = append(f.kinds, e.Kind)
			f.runs = append(f.runs, run)
		},
	}
}

// refs are every ref of dir with its sha.
func (f *fixture) refs(dir string) string {
	return f.git(dir, "for-each-ref", "--format=%(refname) %(objectname)")
}

func TestTagOf(t *testing.T) {
	t.Parallel()

	f := newFixture(t, false)
	released := f.commit("Add b", "b.txt")
	f.git(f.root, "tag", "v1.9.0")
	f.git(f.root, "tag", "v1.10.0")
	f.git(f.root, "tag", "zz")
	untagged := f.commit("Add c", "c.txt")
	other := f.commit("Add d", "d.txt")
	f.git(f.root, "tag", "nightly")

	for rev, want := range map[string]string{released: "v1.10.0", untagged: "", other: ""} {
		if got, err := TagOf(f.ctx(), f.root, rev); err != nil || got != want {
			t.Errorf("TagOf(%s) = %q, %v; want %q", rev, got, err, want)
		}
	}
}

func TestReleasePushesOneCommit(t *testing.T) {
	t.Parallel()

	f := newFixture(t, true)
	f.commit("[issue/1-b] Add b", "b.txt")
	f.git(f.root, "branch", "lane")
	main := f.commit("[lane] Add c", "c.txt")
	lane := f.git(f.root, "rev-parse", "lane")

	const notes = "## Board\n\n- Rows open faster\n\n## Updates\n\n- The text is yours to edit"

	if err := f.releaser().Release(f.ctx(), "v1.0.1", "\n"+notes+"\n"); err != nil {
		t.Fatal(err)
	}

	pushed := f.git(f.origin, "rev-parse", "main")
	if f.git(f.origin, "rev-parse", "main^") != f.git(f.root, "rev-parse", "v1.0.0^{commit}") ||
		f.git(f.origin, "rev-parse", "main^{tree}") != f.git(f.root, "rev-parse", "main^{tree}") ||
		f.git(f.origin, "rev-parse", "v1.0.1") != pushed || f.git(f.root, "rev-parse", "v1.0.1") != pushed {
		t.Errorf("origin:\n%s", f.refs(f.origin))
	}

	if msg := f.git(f.origin, "log", "-1", "--format=%B", "main"); msg != "v1.0.1\n\n"+notes {
		t.Errorf("message %q", msg)
	}

	if at := f.git(f.origin, "log", "-1", "--format=%ai %ci", "main"); strings.Count(at, "+0000") != 2 {
		t.Errorf("dates %q, want UTC", at)
	}

	if f.git(f.root, "rev-parse", "main") != main || f.git(f.root, "rev-parse", "lane") != lane ||
		f.git(f.root, "rev-parse", RefReleased) != main {
		t.Errorf("local:\n%s", f.refs(f.root))
	}

	if !slices.Equal(f.kinds, []string{KindStarted, KindPushed}) || f.runs[1].SHA != pushed || f.runs[1].Notes != notes {
		t.Errorf("journal %v %+v", f.kinds, f.runs)
	}

	s, err := View(f.ctx(), f.root)
	if err != nil || s.Tag != "v1.0.1" || s.Count != 0 || s.Patch != "v1.0.2" || s.Minor != "v1.1.0" {
		t.Errorf("view %+v, %v", s, err)
	}
}

func TestReleaseCoAuthors(t *testing.T) {
	t.Parallel()

	f := newFixture(t, true)
	land := func(number int, author, file string) {
		f.commit("Add "+file, file)
		f.git(f.root, "commit", "-q", "--amend", "--no-edit", "--author="+author)
		f.landed = append(f.landed, Landed{Number: number, SHA: f.git(f.root, "rev-parse", "--short", "HEAD")})
	}

	// An event with no commit matches none.
	f.landed = append(f.landed, Landed{Number: 9})

	// #1 is in the release before the span.
	land(1, "old <old@x>", "old.txt")

	if err := f.releaser().Release(f.ctx(), "v1.0.1", ""); err != nil {
		t.Fatal(err)
	}

	land(2, "ann <ann@x>", "b.txt")
	land(3, "bob <bob@x>", "c.txt")
	land(4, "ann <ann@x>", "d.txt")

	if err := f.releaser().Release(f.ctx(), "v1.0.2", "- Files\n- More files"); err != nil {
		t.Fatal(err)
	}

	want := "v1.0.2\n\n- Files\n- More files\n\nCo-authored-by: ann <ann@x>\nCo-authored-by: bob <bob@x>"
	if msg := f.git(f.origin, "log", "-1", "--format=%B", "main"); msg != want {
		t.Errorf("message %q", msg)
	}

	if run := f.runs[len(f.runs)-1]; !slices.Equal(run.Pulls, []int{4, 3, 2}) && !slices.Equal(run.Pulls, []int{2, 3, 4}) {
		t.Errorf("pulls %v", run.Pulls)
	}

	f.commit("Add e", "e.txt")

	if err := f.releaser().Release(f.ctx(), "v1.0.3", ""); err != nil {
		t.Fatal(err)
	}

	if msg := f.git(f.origin, "log", "-1", "--format=%B", "main"); msg != "v1.0.3" {
		t.Errorf("message without notes and pull requests %q", msg)
	}
}

func TestReleaseRefuses(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, tag string
		tagged    bool
		change    bool
		names     error
		hits      []string
		notes     string
		textNames error
	}{
		{name: "private name in notes", tag: "v1.0.1", tagged: true, change: true, notes: "Add acme",
			textNames: errors.New("local-names: text holds a name")},
		{name: "secret in notes", tag: "v1.0.1", tagged: true, change: true, notes: "Add b\ntoken gh" + "p_abc"},
		{name: "no tag", tag: "v1.0.1", change: true},
		{name: "not above", tag: "v1.0.0", tagged: true, change: true},
		{name: "not a tag", tag: "next", tagged: true, change: true},
		{name: "nothing new", tag: "v1.0.1", tagged: true},
		{name: "names hit", tag: "v1.0.1", tagged: true, change: true, names: errors.New("local-names: diff holds a name")},
		{name: "secrets hit", tag: "v1.0.1", tagged: true, change: true, hits: []string{"b.txt:1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, c.tagged)
			f.names, f.hits, f.textNames = c.names, c.hits, c.textNames

			if c.change {
				f.commit("Add b", "b.txt")
			}

			origin, local := f.refs(f.origin), f.git(f.root, "tag", "--list")

			err := f.releaser().Release(f.ctx(), c.tag, c.notes)
			if !errors.Is(err, ErrRefused) || len(f.kinds) == 0 || f.kinds[len(f.kinds)-1] != KindRefused ||
				f.runs[len(f.runs)-1].Why == "" {
				t.Fatalf("err %v, journal %v %+v", err, f.kinds, f.runs)
			}

			if f.refs(f.origin) != origin || f.git(f.root, "tag", "--list") != local {
				t.Errorf("origin:\n%s\nlocal tags: %s", f.refs(f.origin), f.git(f.root, "tag", "--list"))
			}

			if pending, _ := ref(f.ctx(), f.root, RefPending); pending != "" {
				t.Errorf("pending %s kept", pending)
			}

			if c.notes != "" && (!slices.Equal(f.kinds, []string{KindRefused}) || f.runs[0].Notes != "") {
				t.Errorf("refused notes: %v %+v", f.kinds, f.runs)
			}
		})
	}
}

func TestPublishRelease(t *testing.T) {
	t.Parallel()

	const (
		page  = "https://github.com/me/patrol/releases/tag/v1.0.1"
		notes = "Add {owner}/{repo}\n\nAdd b"
	)

	broken := errors.New("gh: HTTP 502")

	for _, c := range []struct {
		name         string
		create, view error
		url          string
		err          error
	}{
		{name: "created", url: page},
		{name: "exists after a cut-off run", create: broken, url: page},
		{name: "gh fails", create: broken, view: errors.New("release not found"), err: broken},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			var sent, file string

			gh := func(_ context.Context, _ string, args ...string) ([]byte, error) {
				if args[1] == "view" {
					return []byte(page + "\n"), c.view
				}

				file = args[slices.Index(args, "--notes-file")+1]
				got, err := os.ReadFile(file)
				sent = string(got)

				return []byte(page + "\n"), errors.Join(err, c.create)
			}

			url, err := Publish(t.Context(), gh, "/r", "v1.0.1", notes)
			if url != c.url || !errors.Is(err, c.err) || sent != notes {
				t.Errorf("url %q, err %v, notes %q", url, err, sent)
			}

			if _, serr := os.Stat(file); !errors.Is(serr, os.ErrNotExist) {
				t.Errorf("notes file kept: %v", serr)
			}
		})
	}
}

func TestReleaseSignsAsConfigured(t *testing.T) {
	t.Parallel()

	f := newFixture(t, true)
	f.commit("Add b", "b.txt")
	f.sign = true
	origin := f.refs(f.origin)

	err := f.releaser().Release(f.ctx(), "v1.0.1", "")
	if err == nil || errors.Is(err, ErrRefused) || !slices.Equal(f.kinds, []string{KindFailed}) || f.refs(f.origin) != origin {
		t.Fatalf("err %v, journal %v, origin:\n%s", err, f.kinds, f.refs(f.origin))
	}
}

func TestReleaseResumesPush(t *testing.T) {
	t.Parallel()

	const notes = "## Board\n\n- Rows open faster"

	for _, c := range []struct {
		name, first, again, message string
		same                        bool
	}{
		{name: "same notes", first: notes, again: notes, message: "v1.0.1\n\n" + notes, same: true},
		{name: "other notes", first: notes, again: "- Rows", message: "v1.0.1\n\n- Rows"},
		{name: "no notes", again: "v1.0.1", message: "v1.0.1", same: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()

			f := newFixture(t, true)
			f.commit("Add b", "b.txt")
			f.git(f.root, "remote", "set-url", "origin", f.origin+"-gone")

			err := f.releaser().Release(f.ctx(), "v1.0.1", c.first)
			pending, _ := ref(f.ctx(), f.root, RefPending)

			if err == nil || errors.Is(err, ErrRefused) || f.kinds[len(f.kinds)-1] != KindFailed || pending == "" {
				t.Fatalf("err %v, journal %v, pending %q", err, f.kinds, pending)
			}

			f.git(f.root, "remote", "set-url", "origin", f.origin)

			if err = f.releaser().Release(f.ctx(), "v1.0.1", c.again); err != nil {
				t.Fatal(err)
			}

			got, msg := f.git(f.origin, "rev-parse", "main"), f.git(f.origin, "log", "-1", "--format=%B", "main")
			if (got == pending) != c.same || msg != c.message {
				t.Errorf("pushed %s with %q, pending %s", got, msg, pending)
			}

			if left, _ := ref(f.ctx(), f.root, RefPending); left != "" {
				t.Errorf("pending %s left", left)
			}
		})
	}
}

func TestReleaseFirstFromTagTree(t *testing.T) {
	t.Parallel()

	f := newFixture(t, false)
	shipped := f.commit("Add b", "b.txt")
	root := f.git(f.root, "commit-tree", "main^{tree}", "-m", "v1.0.0")
	f.git(f.root, "tag", "v1.0.0", root)
	f.commit("[lane] Add c", "c.txt")
	f.commit("[issue/2-d] Add d", "d.txt")

	s, err := View(f.ctx(), f.root)
	if err != nil || s.Released != shipped || s.TagSHA != root || s.Count != 2 || !slices.Equal(s.Subjects, []string{"Add d", "Add c"}) {
		t.Errorf("view %+v, %v", s, err)
	}
}

func TestPulls(t *testing.T) {
	t.Parallel()

	const (
		list = `[{"number":2,"title":"b","url":"u2","headRefOid":"h2","author":{"login":"bob"}},` +
			`{"number":1,"title":"a","url":"u1","headRefOid":"h1","author":{"login":"ann"}}]`
		right = `{"permissions":{"push":true}}`
	)

	broken := errors.New("gh: HTTP 502")
	pulls := func(push bool) []Pull {
		return []Pull{
			{Number: 2, Title: "b", Author: "bob", URL: "u2", Head: "h2", Check: CheckPending, Push: push},
			{Number: 1, Title: "a", Author: "ann", URL: "u1", Head: "h1", Check: CheckFailed, Push: push},
		}
	}

	for _, c := range []struct {
		name, list, repo  string
		checkErr, repoErr error
		want              []Pull
		repoReads         int
	}{
		{name: "with the right", list: list, repo: right, want: pulls(true), repoReads: 1},
		{name: "no permissions", list: list, repo: `{}`, want: pulls(false), repoReads: 1},
		{name: "failed check read", list: list, repo: right, checkErr: broken, repoReads: 1},
		{name: "failed repository read", list: list, repoErr: broken, repoReads: 1},
		{name: "empty list", list: `[]`, repoErr: broken, want: []Pull{}},
	} {
		reads := 0

		gh := func(_ context.Context, _ string, args ...string) ([]byte, error) {
			switch {
			case args[0] == "pr":
				return []byte(c.list), nil
			case args[1] == "repos/"+repoHolder:
				reads++

				return []byte(c.repo), c.repoErr
			case strings.Contains(args[1], "/h1/"):
				return []byte(`{"check_runs":[{"status":"completed","conclusion":"failure"}]}`), c.checkErr
			}

			return []byte(`{"check_runs":[]}`), nil
		}

		got, err := Pulls(t.Context(), gh, "/r")
		if (c.want == nil) != errors.Is(err, broken) || (got == nil) != (c.want == nil) || !slices.Equal(got, c.want) {
			t.Errorf("%s: pulls %+v, %v", c.name, got, err)
		}

		if reads != c.repoReads {
			t.Errorf("%s: %d repository reads, want %d", c.name, reads, c.repoReads)
		}
	}
}

func TestCheckFolds(t *testing.T) {
	t.Parallel()

	const (
		running = `{"status":"in_progress","conclusion":null,"html_url":"https://x/run"}`
		ok      = `{"status":"completed","conclusion":"success","html_url":"https://x/ok"}`
		bad     = `{"status":"completed","conclusion":"failure","html_url":"https://x/bad"}`
	)

	for _, c := range []struct {
		runs, state, url string
	}{
		{"", CheckPending, ""},
		{running + "," + ok, CheckRunning, "https://x/run"},
		{ok + "," + ok, CheckPassed, "https://x/ok"},
		{ok + "," + running + "," + bad, CheckFailed, "https://x/bad"},
	} {
		var args []string

		gh := func(_ context.Context, _ string, a ...string) ([]byte, error) {
			args = a

			return []byte(`{"total_count":1,"check_runs":[` + c.runs + `]}`), nil
		}

		state, url, err := Check(t.Context(), gh, "/r", "abc")
		if err != nil || state != c.state || url != c.url || !strings.Contains(strings.Join(args, " "), "commits/abc/check-runs") {
			t.Errorf("%s: %s %s %v %v", c.runs, state, url, err, args)
		}
	}

	for url, want := range map[string]string{
		"git@github.com:me/patrol.git": "me/patrol", "https://github.com/me/patrol": "me/patrol",
		"ssh://git@github.com/me/patrol.git": "me/patrol", "https://git.example/me/patrol.git": "",
	} {
		if got := githubRepo(url); got != want {
			t.Errorf("githubRepo(%s) = %q, want %q", url, got, want)
		}
	}
}
