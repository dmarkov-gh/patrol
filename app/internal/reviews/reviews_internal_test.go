package reviews

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"patrol/internal/gitlab"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/testkit"
	"patrol/internal/tracker"
)

func TestNormalize(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"git@gitlab.example:acme/Pictures.git":            "gitlab.example/acme/pictures",
		"ssh://git@gitlab.example:2222/acme/pictures.git": "gitlab.example/acme/pictures",
		"https://gitlab.example/acme/backend/tools.git":   "gitlab.example/acme/backend/tools",
		"https://user@gitlab.example/acme/backend/tools":  "gitlab.example/acme/backend/tools",
	} {
		if got := normalize(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestCanonicalURL(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"https://gitlab.example/acme/pictures/-/merge_requests/122":       "https://gitlab.example/acme/pictures/-/merge_requests/122",
		"https://gitlab.example/acme/pictures/-/merge_requests/122/diffs": "https://gitlab.example/acme/pictures/-/merge_requests/122",
		"https://gitlab.example/acme/a/b/-/merge_requests/7?tab=1#note_5": "https://gitlab.example/acme/a/b/-/merge_requests/7",
		"https://gitlab.example/acme/pictures/-/pipelines/5":              "https://gitlab.example/acme/pictures/-/pipelines/5",
	} {
		if got := canonicalURL(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// A rebase shifts hunk positions but not the patches; a changed line or file is a new push.
func TestSameDiffs(t *testing.T) {
	t.Parallel()

	a := []gitlab.Diff{{NewPath: "a.go", Diff: "@@ -10,3 +10,4 @@ func f() {\n ctx\n+x := 1\n"}, {NewPath: "b.go", Diff: "@@ -1 +1,2 @@\n+b\n"}}
	rebased := []gitlab.Diff{{NewPath: "b.go", Diff: "@@ -1 +1,2 @@\n+b\n"}, {NewPath: "a.go", Diff: "@@ -14,3 +14,4 @@ func f() {\n ctx\n+x := 1\n"}}
	changed := []gitlab.Diff{{NewPath: "a.go", Diff: "@@ -10,3 +10,4 @@ func f() {\n ctx\n+x := 2\n"}, {NewPath: "b.go", Diff: "@@ -1 +1,2 @@\n+b\n"}}
	mode := []gitlab.Diff{{NewPath: "a.go", BMode: "100755", Diff: a[0].Diff}, a[1]}

	if !sameDiffs(a, rebased) {
		t.Error("a rebase read as a change")
	}

	if sameDiffs(a, changed) || sameDiffs(a, a[:1]) || sameDiffs(a, mode) {
		t.Error("a change read as a rebase")
	}
}

func TestPrepareBadURL(t *testing.T) {
	t.Parallel()

	_, err := (&Reviews{}).Prepare(t.Context(), &tracker.Item{MR: "https://h/p/-/pipelines/1"})
	if !errors.Is(err, ErrArgs) {
		t.Errorf("err %v, want ErrArgs", err)
	}
}

func TestReplies(t *testing.T) {
	t.Parallel()

	const approval = `{"id":"d0","notes":[{"author":{"username":"me"},"system":true,"created_at":"2","body":"approved"}]}`

	note := func(who, at, rest string) string {
		return fmt.Sprintf(`{"author":{"username":%q},"created_at":%q%s}`, who, at, rest)
	}
	thread := func(notes ...string) string { return `{"id":"d1","notes":[` + strings.Join(notes, ",") + `]}` }

	const (
		body     = `,"body":"hi"`
		resolved = `,"body":"hi","resolvable":true,"resolved":true`
		onLine   = `,"body":"hi","position":{"new_path":"a.go","new_line":1}`
	)

	for name, c := range map[string]struct {
		discussions []string
		since       string
		want        []string
		newest      string
	}{
		"my open thread": {[]string{thread(note("me", "1", body), note("ann", "3", body), note("me", "4", body), note("ann", "5", body))},
			"3", []string{"ann on d1: hi"}, "5"},
		"my resolved thread": {[]string{thread(note("me", "1", resolved), note("ann", "3", resolved))}, "", []string{"ann on d1: hi"}, "3"},
		"another's thread I wrote in": {[]string{thread(note("bob", "1", onLine), note("me", "2", onLine), note("bob", "3", onLine))},
			"", []string{"bob on d1: hi"}, "3"},
		"a thread without my note": {[]string{approval, thread(note("bob", "3", onLine), note("ann", "4", onLine))}, "", nil, ""},
		"the author's comment after my approval": {[]string{thread(note("ann", "3", body)), approval}, "",
			[]string{"ann on d1: hi"}, "3"},
		"the author's comment before my first note": {[]string{thread(note("ann", "1", body)), approval}, "", nil, ""},
		"an MR without my note":                     {[]string{thread(note("ann", "3", body))}, "", nil, ""},
		"a third person's comment":                  {[]string{approval, thread(note("bob", "3", body))}, "", nil, ""},
		"a system note":                             {[]string{approval, thread(note("ann", "3", body+`,"system":true`))}, "", nil, ""},
		"a reply under a quote": {[]string{approval, thread(note("ann", "3", `,"body":"> fix it\n\ndone\nmore"`))}, "",
			[]string{"ann on d1: done"}, "3"},
		"only a quote": {[]string{approval, thread(note("ann", "3", `,"body":"> fix it"`))}, "", []string{"ann on d1: > fix it"}, "3"},
	} {
		r := reviewsOver(t.TempDir(), func(q *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()

			if strings.HasSuffix(q.URL.Path, "/user") {
				_, _ = rec.WriteString(`{"username":"me"}`)
			} else {
				_, _ = rec.WriteString("[" + strings.Join(c.discussions, ",") + "]")
			}

			return rec.Result(), nil
		})

		got, newest, err := r.Replies(t.Context(), glMR+"1", "ann", c.since)
		if err != nil || !slices.Equal(got, c.want) || newest != c.newest {
			t.Errorf("%s: %q at %q, %v; want %q at %q", name, got, newest, err, c.want, c.newest)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPostRefusedOnAMovedHead(t *testing.T) {
	t.Parallel()

	var posts int

	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()

		switch {
		case r.Method == http.MethodPost:
			posts++
			_, _ = rec.WriteString("{}")
		case strings.HasSuffix(r.URL.Path, "/merge_requests/1"):
			_, _ = rec.WriteString(`{"sha":"b2"}`)
		default:
			_, _ = rec.WriteString("[]")
		}

		return rec.Result(), nil
	})

	r := &Reviews{gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}},
		&http.Client{Transport: rt})}
	fs := []tracker.Finding{{N: 1, Text: "nil deref"}}
	i := &tracker.Item{MR: "https://gl.test/g/svc/-/merge_requests/1", SHA: "a1"}

	var posted []int

	mark := func(n int) error {
		posted = append(posted, n)

		return nil
	}

	if err := r.Post(t.Context(), i, fs, mark); !errors.Is(err, ErrHead) || len(posted) != 0 || posts != 0 {
		t.Fatalf("posted %v %v with %d posts, want ErrHead and nothing posted", posted, err, posts)
	}

	i.SHA = "b2"

	if err := r.Post(t.Context(), i, fs, mark); err != nil || len(posted) != 1 || posts != 1 {
		t.Fatalf("posted %v %v with %d posts at the head, want one", posted, err, posts)
	}
}

func TestRequestChangesSetsTheStateOnce(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		reviewers string
		want      error
	}{
		{"requested", `[{"user":{"username":"me"},"state":"requested_changes"}]`, nil},
		{"reviewed only", `[{"user":{"username":"me"},"state":"reviewed"}]`, ErrNoRequestChanges},
		{"not a reviewer", `[{"user":{"username":"other"},"state":"requested_changes"}]`, ErrNoRequestChanges},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var posts []string

			rt := roundTrip(func(r *http.Request) (*http.Response, error) {
				return requestChangesReply(r, tc.reviewers, &posts), nil
			})

			r := &Reviews{gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}},
				&http.Client{Transport: rt})}
			i := &tracker.Item{MR: "https://gl.test/g/svc/-/merge_requests/1", SHA: "a1"}

			if err := r.RequestChanges(t.Context(), i); !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}

			if len(posts) != 1 || !strings.Contains(posts[0], "/draft_notes/bulk_publish ") ||
				!strings.Contains(posts[0], `"reviewer_state":"requested_changes"`) {
				t.Fatalf("posts %q, want one bulk_publish with reviewer_state and no /notes", posts)
			}
		})
	}
}

// requestChangesReply answers GitLab for the MR at head a1 and my reviewers; each POST is added to posts as "path body".
func requestChangesReply(r *http.Request, reviewers string, posts *[]string) *http.Response {
	rec := httptest.NewRecorder()

	switch {
	case r.Method == http.MethodPost:
		body, _ := io.ReadAll(r.Body)
		*posts = append(*posts, r.URL.Path+" "+string(body))

		_, _ = rec.WriteString("{}")
	case strings.HasSuffix(r.URL.Path, "/merge_requests/1"):
		_, _ = rec.WriteString(`{"sha":"a1"}`)
	case strings.HasSuffix(r.URL.Path, "/user"):
		_, _ = rec.WriteString(`{"username":"me"}`)
	case strings.HasSuffix(r.URL.Path, "/reviewers"):
		_, _ = rec.WriteString(reviewers)
	default:
		_, _ = rec.WriteString("[]")
	}

	return rec.Result()
}

func TestApproveSkipsAlreadyApproved(t *testing.T) {
	t.Parallel()

	posts := approveOver(t, "me")
	if len(posts) != 0 {
		t.Fatalf("posts %q, want none for an MR I approved", posts)
	}
}

func TestApproveApprovesOnce(t *testing.T) {
	t.Parallel()

	posts := approveOver(t, "bob")
	if len(posts) != 1 || !strings.HasSuffix(strings.Fields(posts[0])[0], "/approve") || !strings.Contains(posts[0], `"sha":"a1"`) {
		t.Fatalf("posts %q, want one /approve with the sha", posts)
	}
}

func TestApprovedReadsMyApproval(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		approver string
		want     bool
	}{{"me", true}, {"bob", false}} {
		rt := roundTrip(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()

			switch {
			case strings.HasSuffix(r.URL.Path, "/user"):
				_, _ = rec.WriteString(`{"username":"me"}`)
			case strings.HasSuffix(r.URL.Path, "/approvals"):
				_, _ = rec.WriteString(`{"approved_by":[{"user":{"username":"` + c.approver + `"}}]}`)
			default:
				_, _ = rec.WriteString("{}")
			}

			return rec.Result(), nil
		})

		r := &Reviews{gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}},
			&http.Client{Transport: rt})}

		got, err := r.Approved(t.Context(), &tracker.Item{MR: "https://gl.test/g/svc/-/merge_requests/1"})
		if err != nil || got != c.want {
			t.Errorf("approved by %s: %v, %v; want %v", c.approver, got, err, c.want)
		}
	}
}

// approveOver approves the MR at head a1 that approver approved, and returns the POSTs as "path body".
func approveOver(t *testing.T, approver string) []string {
	t.Helper()

	var posts []string

	rt := roundTrip(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()

		switch {
		case r.Method == http.MethodPost:
			body, _ := io.ReadAll(r.Body)
			posts = append(posts, r.URL.Path+" "+string(body))

			_, _ = rec.WriteString("{}")
		case strings.HasSuffix(r.URL.Path, "/merge_requests/1"):
			_, _ = rec.WriteString(`{"sha":"a1"}`)
		case strings.HasSuffix(r.URL.Path, "/user"):
			_, _ = rec.WriteString(`{"username":"me"}`)
		case strings.HasSuffix(r.URL.Path, "/approvals"):
			_, _ = rec.WriteString(`{"approved_by":[{"user":{"username":"` + approver + `"}}]}`)
		default:
			_, _ = rec.WriteString("[]")
		}

		return rec.Result(), nil
	})

	r := &Reviews{gitlab: gitlab.NewWithHTTP(&gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}},
		&http.Client{Transport: rt})}
	i := &tracker.Item{MR: "https://gl.test/g/svc/-/merge_requests/1", SHA: "a1"}

	if err := r.Approve(t.Context(), i); err != nil {
		t.Fatal(err)
	}

	return posts
}

func wantMR(t *testing.T, got *tracker.MRReview, head, pipeline string, draft bool) {
	t.Helper()

	if got.Head != head || got.Pipeline != pipeline || got.Draft != draft {
		t.Errorf("%+v, want head %s pipeline %q draft %t", got, head, pipeline, draft)
	}
}

const glMR = "https://gl.test/g/svc/-/merge_requests/"

// serveToReview lists three MRs; MR 2 is approved by me, MR 1 and 3 by someone else; the MR named fail answers 500.
func serveToReview(fail string) roundTrip {
	mrs := map[string]string{
		"1": `{"sha":"a1","title":"One","draft":false,"head_pipeline":{"sha":"a1","status":"running"}}`,
		"2": `{"sha":"b2","title":"Two","draft":true,"head_pipeline":{"sha":"old","status":"success"}}`,
		"3": `{"sha":"c3","title":"Three","head_pipeline":null}`,
	}

	return func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()

		n := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]

		switch {
		case n == "merge_requests":
			_, _ = rec.WriteString(`[{"web_url":"` + glMR + `1"},{"web_url":"` + glMR + `2"},{"web_url":"` + glMR + `3"}]`)
		case n == "user":
			_, _ = rec.WriteString(`{"username":"me"}`)
		case n == "approvals" && strings.Contains(r.URL.Path, "/merge_requests/2/"):
			_, _ = rec.WriteString(`{"approved_by":[{"user":{"username":"me"}}]}`)
		case n == "approvals":
			_, _ = rec.WriteString(`{"approved_by":[{"user":{"username":"bob"}}]}`)
		case n == fail:
			rec.WriteHeader(http.StatusInternalServerError)
		default:
			_, _ = rec.WriteString(mrs[n])
		}

		return rec.Result(), nil
	}
}

func reviewsOver(repos string, rt roundTrip) *Reviews {
	cfg := &gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}, Parallel: 2}

	return New(&paths.Paths{Repos: repos}, gitlab.NewWithHTTP(cfg, &http.Client{Transport: rt}))
}

func wantApproved(t *testing.T, got []tracker.MRReview, want ...bool) {
	t.Helper()

	for k := range want {
		if got[k].Approved != want[k] {
			t.Errorf("MR %d approved %t, want %t", k+1, got[k].Approved, want[k])
		}
	}
}

func TestToReviewReadsEachMR(t *testing.T) {
	t.Parallel()

	repos := t.TempDir()
	r := reviewsOver(repos, serveToReview(""))

	got, err := r.ToReview(t.Context())
	if err != nil || len(got) != 3 {
		t.Fatalf("listed %+v: %v", got, err)
	}

	wantMR(t, &got[0], "a1", "running", false)
	wantMR(t, &got[1], "b2", "pending", true)
	wantMR(t, &got[2], "c3", "", false)
	wantApproved(t, got, false, true, false)

	if got[0].Repo != "g/svc" {
		t.Fatalf("no checkout: repo %q, want the project path", got[0].Repo)
	}

	cloneAt(t, filepath.Join(repos, "gitlab", "g", "svc-go"), "git@gl.test:g/svc.git")

	r.remotesAt = r.remotesAt.Add(-r.missTTL)

	if got, err = r.ToReview(t.Context()); err != nil || got[0].Repo != "gitlab/g/svc-go" {
		t.Fatalf("a clone within the hour: %+v %v, want its checkout", got, err)
	}

	if _, err = reviewsOver(repos, serveToReview("2")).ToReview(t.Context()); err == nil {
		t.Fatal("one failed fetch left the poll whole")
	}
}

// serveOne answers MR 1 open and reviewed by me, 2 merged, 3 closed and 4 open with another reviewer; I approved all.
func serveOne(asked *[]string) roundTrip {
	mrs := map[string]string{
		"1": `{"sha":"a1","state":"opened","title":"One","draft":true,"reviewers":[{"username":"bob"},{"username":"me"}],` +
			`"head_pipeline":{"sha":"a1","status":"running"}}`,
		"2": `{"sha":"b2","state":"merged","reviewers":[{"username":"me"}]}`,
		"3": `{"sha":"c3","state":"closed","reviewers":[{"username":"me"}]}`,
		"4": `{"sha":"d4","state":"opened","reviewers":[{"username":"bob"}]}`,
	}

	return func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()

		*asked = append(*asked, r.URL.Path)

		switch n := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]; n {
		case "user":
			_, _ = rec.WriteString(`{"username":"me"}`)
		case "approvals":
			_, _ = rec.WriteString(`{"approved_by":[{"user":{"username":"me"}}]}`)
		default:
			_, _ = rec.WriteString(mrs[n])
		}

		return rec.Result(), nil
	}
}

func TestOneListed(t *testing.T) {
	t.Parallel()

	var asked []string

	m, listed, err := reviewsOver(t.TempDir(), serveOne(&asked)).One(t.Context(), glMR+"1")
	if err != nil || !listed || m.MR != glMR+"1" || m.Repo != "g/svc" || !m.Approved {
		t.Fatalf("open MR I review: %+v listed %t %v, want it listed and approved", m, listed, err)
	}

	wantMR(t, &m, "a1", "running", true)
}

func TestOneUnlisted(t *testing.T) {
	t.Parallel()

	for _, n := range []string{"2", "3", "4"} {
		var asked []string

		m, listed, err := reviewsOver(t.TempDir(), serveOne(&asked)).One(t.Context(), glMR+n)
		if err != nil || listed || m.Head == "" || m.Approved {
			t.Errorf("MR %s: %+v listed %t %v, want its facts unlisted and not approved", n, m, listed, err)
		}

		if slices.ContainsFunc(asked, func(p string) bool { return strings.HasSuffix(p, "/approvals") }) {
			t.Errorf("MR %s: approvals read for an MR I do not review", n)
		}
	}
}

func cloneAt(t *testing.T, dir, origin string) {
	t.Helper()

	for _, args := range [][]string{{"init", "-q", dir}, {"-C", dir, "remote", "add", "origin", origin}} {
		if out, err := exec.CommandContext(t.Context(), "git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
}

func tgit(t *testing.T, dir string, args ...string) string {
	t.Helper()

	full := append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)

	out, err := exec.CommandContext(t.Context(), "git", full...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}

	return strings.TrimSpace(string(out))
}

func commitFile(t *testing.T, dir, name string) string {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
		t.Fatal(err)
	}

	tgit(t, dir, "add", name)
	tgit(t, dir, "commit", "-q", "-m", name)

	return tgit(t, dir, "rev-parse", "HEAD")
}

// forked is a repo whose main gained a commit after the branch forked and was merged into the branch.
type forked struct {
	dir                         string
	fork, own1, own2, tip, head string
}

func newForked(t *testing.T) forked {
	t.Helper()

	origin := filepath.Join(t.TempDir(), "origin.git")
	tgit(t, t.TempDir(), "init", "-q", "--bare", "-b", "main", origin)

	f := forked{dir: t.TempDir()}
	tgit(t, f.dir, "init", "-q", "-b", "main")
	tgit(t, f.dir, "remote", "add", "origin", origin)

	f.fork = commitFile(t, f.dir, "base.txt")
	tgit(t, f.dir, "checkout", "-q", "-b", "feature")
	f.own1 = commitFile(t, f.dir, "own1.txt")
	f.own2 = commitFile(t, f.dir, "own2.txt")
	tgit(t, f.dir, "checkout", "-q", "main")
	f.tip = commitFile(t, f.dir, "main.txt")
	tgit(t, f.dir, "push", "-q", "origin", "main")
	tgit(t, f.dir, "checkout", "-q", "feature")
	tgit(t, f.dir, "merge", "-q", "--no-ff", "-m", "merge main", "main")
	f.head = commitFile(t, f.dir, "own3.txt")
	tgit(t, f.dir, "fetch", "-q", "origin", "main")

	return f
}

func TestRangesBaseIsForkOnFreshTarget(t *testing.T) {
	t.Parallel()

	f := newForked(t)

	base, since, rebased, moved, err := ranges(t.Context(), f.dir, "main", f.head, "", "", true)
	if err != nil || base != f.tip || since != "" || rebased || moved {
		t.Fatalf("ranges: %q %q %t %t %v, want base %q", base, since, rebased, moved, err, f.tip)
	}

	files := strings.Fields(tgit(t, f.dir, "diff", "--name-only", base, f.head))
	if want := []string{"own1.txt", "own2.txt", "own3.txt"}; !slices.Equal(files, want) {
		t.Errorf("diff base..head holds %v, want %v", files, want)
	}
}

func TestRangesFetchFailedUsesAPIBase(t *testing.T) {
	t.Parallel()

	f := newForked(t)

	base, since, _, _, err := ranges(t.Context(), f.dir, "main", f.head, "", f.fork, false)
	if err != nil || base != f.fork || since != "" {
		t.Errorf("with the API base: %q %v, want %q", base, err, f.fork)
	}

	base, since, rebased, _, err := ranges(t.Context(), f.dir, "main", f.head, "", "", false)
	if !errors.Is(err, ErrNoBase) || base != "" || since != "" || rebased {
		t.Errorf("no API base after a failed fetch: %v, want ErrNoBase", err)
	}
}

func TestRangesMainMergedSinceReview(t *testing.T) {
	t.Parallel()

	f := newForked(t)

	_, since, rebased, moved, err := ranges(t.Context(), f.dir, "main", f.head, f.own1, "", true)
	if err != nil || since != "" || rebased || !moved {
		t.Fatalf("ranges: since %q rebased %t moved %t %v, want no since and a moved base", since, rebased, moved, err)
	}
}

func TestRangesPlainDelta(t *testing.T) {
	t.Parallel()

	f := newForked(t)

	base, since, rebased, moved, err := ranges(t.Context(), f.dir, "main", f.own2, f.own1, "", true)
	if err != nil || base != f.fork || since != f.own1 || rebased || moved {
		t.Fatalf("ranges: %q %q %t %t %v, want base %q since %q", base, since, rebased, moved, err, f.fork, f.own1)
	}

	_, since, rebased, _, err = ranges(t.Context(), f.dir, "main", f.own2, f.tip, "", true)
	if err != nil || since != "" || !rebased {
		t.Errorf("a reviewed sha off the branch: since %q rebased %t %v, want a rebase", since, rebased, err)
	}
}

func TestReviewsFetchSerializedPerRepo(t *testing.T) {
	t.Parallel()

	origin, seed := filepath.Join(t.TempDir(), "origin.git"), t.TempDir()
	tgit(t, t.TempDir(), "init", "-q", "--bare", "-b", "main", origin)
	tgit(t, seed, "init", "-q", "-b", "main")
	tgit(t, seed, "remote", "add", "origin", origin)
	commitFile(t, seed, "base.txt")
	tgit(t, seed, "push", "-q", "origin", "main")

	heads := map[string]string{}

	for _, n := range []string{"1", "2"} {
		tgit(t, seed, "checkout", "-q", "-b", "mr"+n, "main")
		heads[n] = commitFile(t, seed, "mr"+n+".txt")
		tgit(t, seed, "push", "-q", "origin", "HEAD:refs/merge-requests/"+n+"/head")
	}

	repos := t.TempDir()
	cloneAt(t, filepath.Join(repos, "g", "svc"), origin)

	r := reviewsOver(repos, func(*http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()
		_, _ = rec.WriteString(`{"source_branch":"mr","target_branch":"main","title":"T","author":{"username":"ann"}}`)

		return rec.Result(), nil
	})

	host := proc.NewTestHost()
	ctx := proc.With(t.Context(), host)

	var (
		mu      sync.Mutex
		fetches []string
	)

	defer host.TraceGit(func(_ string, args []string) {
		if args[0] != "fetch" {
			return
		}

		mu.Lock()
		defer mu.Unlock()

		fetches = append(fetches, args[len(args)-1])
	})()

	var wg sync.WaitGroup

	for n, head := range heads {
		wg.Go(func() {
			item := &tracker.Item{MR: glMR + n, Repo: "g/svc"}

			if got, err := r.Prepare(ctx, item); err != nil || got.Head != head {
				t.Errorf("MR %s: prepared %+v %v, want its own head %s", n, got, err, head)
			}
		})
	}

	wg.Wait()

	for k := 0; k+1 < len(fetches); k += 2 {
		if !strings.HasPrefix(fetches[k], "refs/merge-requests/") || fetches[k+1] != "main" {
			t.Fatalf("fetches %q: the two fetches of one MR must run together", fetches)
		}
	}
}

// stubGo is a `go` script that appends its cwd, args and env to the returned log and exits with code; ctx names it.
func stubGo(t *testing.T, stderr string, code int) (ctx context.Context, log string) {
	t.Helper()

	log = filepath.Join(t.TempDir(), "calls")
	script := "#!/bin/sh\n{ pwd; echo \"$@\"; env; } >> '" + log + "'\n" +
		"printf '%s' '" + stderr + "' >&2\nexit " + strconv.Itoa(code) + "\n"

	return testkit.FakeBin(t.Context(), t, "go", script), log
}

func TestDownloadModulesRunsInWorktree(t *testing.T) {
	t.Parallel()

	ctx, log := stubGo(t, "", 0)
	dir := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := downloadModules(ctx, dir, 0); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}

	got := string(data)
	want, _ := filepath.EvalSymlinks(dir)

	for _, s := range []string{want + "\n", "mod download\n", "GOWORK=off\n", "GOTOOLCHAIN=local\n"} {
		if !strings.Contains(got, s) {
			t.Errorf("stub go saw %q, want it to hold %q", got, s)
		}
	}
}

func TestDownloadModulesSkipsNoGoMod(t *testing.T) {
	t.Parallel()

	ctx, log := stubGo(t, "", 0)

	if err := downloadModules(ctx, t.TempDir(), 0); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(log); err == nil {
		t.Error("go ran in a directory with no go.mod")
	}
}

// stubPids waits for a stub to write its pid and its child's.
func stubPids(t *testing.T, file string) []int {
	t.Helper()

	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}

		var shell, child int
		if _, err = fmt.Sscan(string(data), &shell, &child); err != nil {
			t.Fatal(err)
		}

		return []int{shell, child}
	}

	t.Fatal("the stub did not start")

	return nil
}

func requireGone(t *testing.T, pids []int) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)

	for _, pid := range pids {
		for !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			if time.Now().After(deadline) {
				t.Fatalf("pid %d outlived its command", pid)
			}

			time.Sleep(10 * time.Millisecond)
		}
	}
}

func TestDownloadModulesEndsOnStop(t *testing.T) {
	t.Parallel()

	h := proc.NewHost()
	defer h.HoldGroups()()

	dir := t.TempDir()
	file := filepath.Join(t.TempDir(), "pids")
	ctx := testkit.FakeBin(proc.With(t.Context(), h), t, "go",
		"#!/bin/sh\nsleep 60 &\necho \"$$ $!\" > '"+file+".tmp'\nmv '"+file+".tmp' '"+file+"'\nwait\n")

	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	returned := make(chan error, 1)

	go func() { returned <- downloadModules(ctx, dir, 0) }()

	pids := stubPids(t, file)

	resume := h.EndHeld()
	defer resume()

	if err := <-returned; !errors.Is(err, proc.ErrStopped) {
		t.Errorf("a stopped download: %v", err)
	}

	requireGone(t, pids)

	if err := downloadModules(ctx, dir, 0); !errors.Is(err, proc.ErrStopped) {
		t.Errorf("a download while stopped: %v", err)
	}
}

func TestDownloadModulesFailureReported(t *testing.T) {
	t.Parallel()

	ctx, _ := stubGo(t, strings.Repeat("x", 2000), 1)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := downloadModules(ctx, dir, 0)
	if err == nil || !strings.Contains(err.Error(), "xxx") {
		t.Fatalf("err = %v, want the stub's stderr", err)
	}

	if n := len(err.Error()); n > modulesErrMax+len("go mod download: ") {
		t.Errorf("error is %d bytes, want it cut to %d", n, modulesErrMax)
	}

	// The odd offset makes a byte cut split a letter.
	ctx, _ = stubGo(t, "x"+strings.Repeat("я", 2000), 1)

	err = downloadModules(ctx, dir, 0)
	if err == nil || !utf8.ValidString(err.Error()) ||
		utf8.RuneCountInString(err.Error()) != modulesErrMax+len("go mod download: ") {
		t.Errorf("err = %v, want %d whole runes of the stub's stderr", err, modulesErrMax)
	}
}

func TestModulesTimeoutFollowsTheSetting(t *testing.T) {
	t.Parallel()

	ctx, _ := stubGo(t, "", 0)

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	r := New(&paths.Paths{}, nil)
	r.SetModulesTimeout(time.Nanosecond)

	if err := downloadModules(ctx, dir, r.modulesWait); err == nil {
		t.Error("a download within a nanosecond passed")
	}
}
