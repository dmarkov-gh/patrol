package tasks

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/card"
	"patrol/internal/forge"
	"patrol/internal/gitlab"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

const adoptKey = "NOTASK-a-1"

type stubTransport func(*http.Request) (*http.Response, error)

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// adoptTasks is a Tasks over a work repo and one checkout "x" whose origin is project g/x; mrs is the GitLab reply.
func adoptTasks(t *testing.T, mrs string) (tk *Tasks, dir string) {
	t.Helper()

	dir = t.TempDir()

	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}
	sh(t, dir, "mkdir _work && git -C _work init -q && mkdir -p repos/x/.claude/worktrees && git -C repos/x init -q && git -C repos/x remote add origin git@gl.test:g/x.git")

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	var gl forge.Forge

	if mrs != "" {
		gl = stubGitlab(t, mrs, http.StatusOK)
	}

	tk = New(p, db, session.New(p, db), gl, card.New(&card.Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db))
	tk.stderr = io.Discard

	return tk, dir
}

// stubGitlab is a client whose MR search answers mrs with status.
func stubGitlab(t *testing.T, mrs string, status int) *gitlab.Client {
	t.Helper()

	rt := stubTransport(func(r *http.Request) (*http.Response, error) {
		if q := r.URL.Query(); q.Get("state") != "all" || q.Get("search") != adoptKey {
			t.Errorf("query %q", r.URL.RawQuery)
		}

		rec := httptest.NewRecorder()
		rec.WriteHeader(status)

		if r.URL.Query().Get("page") == "1" {
			_, _ = rec.WriteString(mrs)
		} else {
			_, _ = rec.WriteString("[]")
		}

		return rec.Result(), nil
	})

	return gitlab.NewWithHTTP(&gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})
}

func TestNewCardAdoptsWorktree(t *testing.T) {
	t.Parallel()

	tk, dir := adoptTasks(t, "")

	for _, b := range []string{adoptKey + "-part", "NOTASK-a-10-x"} {
		if err := os.Mkdir(filepath.Join(dir, "repos", "x", ".claude", "worktrees", b), 0o750); err != nil {
			t.Fatal(err)
		}
	}

	_, got, err := tk.NewCard(t.Context(), adoptKey, "Title")
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 1 || got[0] != (Adopted{Repo: "x", Branch: adoptKey + "-part"}) {
		t.Fatalf("adopted %+v", got)
	}

	c, err := tk.cards.Read(t.Context(), adoptKey)
	if err != nil || len(c.Worktrees) != 1 || c.Worktrees[0].Branch != adoptKey+"-part" {
		t.Errorf("rows %+v, %v", c.Worktrees, err)
	}

	checkAdoptHistory(t, tk)
}

// checkAdoptHistory wants one card commit holding the adopted row and one adopt journal entry.
func checkAdoptHistory(t *testing.T, tk *Tasks) {
	t.Helper()

	subjects, err := tk.workGit(t.Context(), "log", "--format=%s")
	if err != nil {
		t.Fatal(err)
	}

	if strings.TrimSpace(subjects) != "Add "+adoptKey+" card" {
		t.Errorf("commits %q", subjects)
	}

	body, err := tk.workGit(t.Context(), "show", "HEAD:tasks/"+adoptKey+"/task.md")
	if err != nil || !strings.Contains(body, adoptKey+"-part") {
		t.Errorf("committed card %q, %v", body, err)
	}

	events, err := journal.List(t.Context(), tk.db, &journal.Query{Task: adoptKey, Kinds: []string{"adopt", "worktree"}})
	if err != nil || len(events) != 1 || events[0].Kind != "adopt" {
		t.Errorf("journal %+v, %v", events, err)
	}
}

func TestNewCardAdoptsMRs(t *testing.T) {
	t.Parallel()

	mrs := `[
	 {"web_url":"https://gl.test/g/x/-/merge_requests/3","state":"opened","source_branch":"NOTASK-a-1-y"},
	 {"web_url":"https://gl.test/g/x/-/merge_requests/2","state":"merged","source_branch":"NOTASK-a-1-x","merge_commit_sha":"abc123","squash_commit_sha":"zzz"},
	 {"web_url":"https://gl.test/g/x/-/merge_requests/4","state":"merged","source_branch":"NOTASK-a-1","squash_commit_sha":"sq"},
	 {"web_url":"https://gl.test/g/x/-/merge_requests/5","state":"merged","source_branch":"NOTASK-a-10-x","merge_commit_sha":"no"},
	 {"web_url":"https://gl.test/g/other/-/merge_requests/6","state":"merged","source_branch":"NOTASK-a-1-z"}
	]`
	tk, _ := adoptTasks(t, mrs)

	_, got, err := tk.NewCard(t.Context(), adoptKey, "Title")
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 3 {
		t.Fatalf("adopted %+v", got)
	}

	c, err := tk.cards.Read(t.Context(), adoptKey)
	if err != nil {
		t.Fatal(err)
	}

	open := card.Row{Repo: "x", Branch: adoptKey + "-y", URL: "https://gl.test/g/x/-/merge_requests/3", State: card.Open}
	if len(c.Worktrees) != 1 || c.Worktrees[0] != open {
		t.Errorf("open rows %+v", c.Worktrees)
	}

	want := map[string]string{adoptKey + "-x": "abc123", adoptKey: "sq"}

	if len(c.Done) != 2 {
		t.Fatalf("done rows %+v", c.Done)
	}

	for _, r := range c.Done {
		if !mergedRow(&r, want[r.Branch]) {
			t.Errorf("done row %+v", r)
		}
	}
}

func writeTaskFile(t *testing.T, tk *Tasks, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(tk.cards.File(adoptKey)), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(tk.cards.File(adoptKey), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestNewCardAdoptsExistingCard(t *testing.T) {
	t.Parallel()

	tk, dir := adoptTasks(t, "")
	prose := "\nGoal kept.\n\n## Scope\n\nIn: x\n"
	writeTaskFile(t, tk, "# "+adoptKey+" — Old title\n"+card.End+"\n"+prose)

	if err := os.Mkdir(filepath.Join(dir, "repos", "x", ".claude", "worktrees", adoptKey+"-part"), 0o750); err != nil {
		t.Fatal(err)
	}

	_, got, err := tk.NewCard(t.Context(), adoptKey, "")
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 1 || got[0] != (Adopted{Repo: "x", Branch: adoptKey + "-part"}) {
		t.Fatalf("adopted %+v", got)
	}

	checkAdopted(t, tk, prose)

	events, err := journal.List(t.Context(), tk.db, &journal.Query{Task: adoptKey, Kinds: []string{"card"}})
	if err != nil || len(events) != 1 || events[0].Text != "adopted" {
		t.Errorf("journal %+v, %v", events, err)
	}
}

// checkAdopted wants the card back with the old title, one row, the prose as it was and a hold.
func checkAdopted(t *testing.T, tk *Tasks, prose string) {
	t.Helper()

	ctx := t.Context()

	c, err := tk.cards.Read(ctx, adoptKey)
	if err != nil || c.Title != "Old title" || len(c.Worktrees) != 1 {
		t.Errorf("card %+v, %v", c, err)
	}

	if after, perr := tk.cards.Prose(adoptKey); perr != nil || after != prose {
		t.Errorf("prose %q, %v", after, perr)
	}

	if hold, herr := tk.Hold(ctx, adoptKey); herr != nil || hold == "" {
		t.Errorf("hold %q, %v", hold, herr)
	}
}

func TestNewCardOldTitleForNoTask(t *testing.T) {
	t.Parallel()

	tk, _ := adoptTasks(t, "")
	ctx := t.Context()
	writeTaskFile(t, tk, "no header here\n")

	if _, _, err := tk.NewCard(ctx, adoptKey, ""); !errors.Is(err, ErrTitle) {
		t.Fatalf("err %v", err)
	}

	writeTaskFile(t, tk, "# "+adoptKey+" — From header\n"+card.End+"\nbody\n")

	if _, _, err := tk.NewCard(ctx, adoptKey, ""); err != nil {
		t.Fatal(err)
	}

	if c, err := tk.cards.Read(ctx, adoptKey); err != nil || c.Title != "From header" {
		t.Errorf("card %+v, %v", c, err)
	}
}

func TestNewCardRefusesCardRow(t *testing.T) {
	t.Parallel()

	tk, _ := adoptTasks(t, "")

	if _, _, err := tk.NewCard(t.Context(), adoptKey, "Title"); err != nil {
		t.Fatal(err)
	}

	_, _, err := tk.NewCard(t.Context(), adoptKey, "Title")
	if err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("err %v", err)
	}
}

func TestNewCardFreshHasNoHold(t *testing.T) {
	t.Parallel()

	tk, _ := adoptTasks(t, "")

	if _, _, err := tk.NewCard(t.Context(), adoptKey, "Title"); err != nil {
		t.Fatal(err)
	}

	if hold, err := tk.Hold(t.Context(), adoptKey); err != nil || hold != "" {
		t.Errorf("hold %q, %v", hold, err)
	}

	events, err := journal.List(t.Context(), tk.db, &journal.Query{Task: adoptKey, Kinds: []string{"card"}})
	if err != nil || len(events) != 1 || events[0].Text != "created" {
		t.Errorf("journal %+v, %v", events, err)
	}
}

func TestCheckNoCardNamesTaskNew(t *testing.T) {
	t.Parallel()

	tk, _ := adoptTasks(t, "")

	got, err := tk.Check(t.Context(), adoptKey)
	if err != nil || len(got) != 1 || got[0].What != "no card" || got[0].Detail != "" {
		t.Fatalf("no file: %+v, %v", got, err)
	}

	writeTaskFile(t, tk, "# "+adoptKey+" — T\n")

	got, err = tk.Check(t.Context(), adoptKey)
	if err != nil || len(got) != 1 || !strings.Contains(got[0].Detail, "task new "+adoptKey) {
		t.Fatalf("with file: %+v, %v", got, err)
	}
}

func mergedRow(r *card.Row, sha string) bool {
	return r.State == card.Merged && r.MergeSHA == sha && strings.HasPrefix(r.URL, "https://gl.test/g/x/")
}

const mrBase = "https://gl.test/g/x/-/merge_requests/"

// glMR is one MR of the stub's JSON reply.
func glMR(n, state, branch string) string {
	return `{"web_url":"` + mrBase + n + `","state":"` + state + `","source_branch":"` + branch + `","merge_commit_sha":"sha` + n + `"}`
}

// existingCard is a Tasks over a card made with nothing to adopt; the MR search then answers mrs.
func existingCard(t *testing.T, mrs ...string) (tk *Tasks, dir string) {
	t.Helper()

	tk, dir = adoptTasks(t, "[]")

	if _, _, err := tk.NewCard(t.Context(), adoptKey, "Title"); err != nil {
		t.Fatal(err)
	}

	tk.gitlab = stubGitlab(t, "["+strings.Join(mrs, ",")+"]", http.StatusOK)

	return tk, dir
}

func addWorktree(t *testing.T, dir, branch string) {
	t.Helper()

	if err := os.Mkdir(filepath.Join(dir, "repos", "x", ".claude", "worktrees", branch), 0o750); err != nil {
		t.Fatal(err)
	}
}

func setRow(t *testing.T, tk *Tasks, r *card.Row) {
	t.Helper()

	if err := tk.cards.SetRow(t.Context(), adoptKey, r); err != nil {
		t.Fatal(err)
	}
}

func commitCount(t *testing.T, tk *Tasks) int {
	t.Helper()

	out, err := tk.workGit(t.Context(), "log", "--format=%s")
	if err != nil {
		t.Fatal(err)
	}

	return len(strings.Split(strings.TrimSpace(out), "\n"))
}

func cardOf(t *testing.T, tk *Tasks) card.Card {
	t.Helper()

	c, err := tk.cards.Read(t.Context(), adoptKey)
	if err != nil {
		t.Fatal(err)
	}

	return c
}

func holdOf(t *testing.T, tk *Tasks) string {
	t.Helper()

	hold, err := tk.Hold(t.Context(), adoptKey)
	if err != nil {
		t.Fatal(err)
	}

	return hold
}

func TestAdoptFilesMissingParts(t *testing.T) {
	t.Parallel()

	tk, dir := existingCard(t, glMR("3", "opened", adoptKey+"-y"))
	addWorktree(t, dir, adoptKey+"-w")

	got := tk.Adopt(t.Context(), adoptKey)
	if len(got) != 2 {
		t.Fatalf("adopted %+v", got)
	}

	c := cardOf(t, tk)
	open := card.Row{Repo: "x", Branch: adoptKey + "-y", URL: mrBase + "3", State: card.Open}

	if len(c.Worktrees) != 2 || !slices.Contains(c.Worktrees, open) ||
		!slices.Contains(c.Worktrees, card.Row{Repo: "x", Branch: adoptKey + "-w", State: card.Open}) {
		t.Errorf("rows %+v", c.Worktrees)
	}

	if hold := holdOf(t, tk); hold != "" {
		t.Errorf("hold %q", hold)
	}

	if n := commitCount(t, tk); n != 2 {
		t.Errorf("%d commits", n)
	}

	events, err := journal.List(t.Context(), tk.db, &journal.Query{Task: adoptKey, Kinds: []string{"adopt"}})
	if err != nil || len(events) != 2 {
		t.Errorf("journal %+v, %v", events, err)
	}
}

func TestAdoptTwiceAdoptsNothing(t *testing.T) {
	t.Parallel()

	tk, dir := existingCard(t, glMR("3", "opened", adoptKey+"-y"), glMR("4", "merged", adoptKey+"-m"), glMR("5", "closed", adoptKey+"-c"))
	addWorktree(t, dir, adoptKey+"-w")

	if got := tk.Adopt(t.Context(), adoptKey); len(got) != 4 {
		t.Fatalf("first %+v", got)
	}

	before, hold := commitCount(t, tk), holdOf(t, tk)

	if got := tk.Adopt(t.Context(), adoptKey); len(got) != 0 {
		t.Errorf("second %+v", got)
	}

	if n := commitCount(t, tk); n != before {
		t.Errorf("commits %d, was %d", n, before)
	}

	if holdOf(t, tk) != hold {
		t.Errorf("hold changed")
	}
}

func TestAdoptKeepsMergedAndClosedParts(t *testing.T) {
	t.Parallel()

	tk, dir := existingCard(t, glMR("7", "opened", adoptKey+"-m"), glMR("8", "opened", adoptKey+"-c"))
	merged := card.Row{Repo: "x", Branch: adoptKey + "-m", URL: mrBase + "1", State: card.Merged, MergeSHA: "abc"}
	closed := card.Row{Repo: "x", Branch: adoptKey + "-c", URL: mrBase + "2", State: card.Closed}

	setRow(t, tk, &merged)
	setRow(t, tk, &closed)
	addWorktree(t, dir, adoptKey+"-m")

	if got := tk.Adopt(t.Context(), adoptKey); len(got) != 0 {
		t.Fatalf("adopted %+v", got)
	}

	c := cardOf(t, tk)
	if len(c.Worktrees) != 0 || len(c.Done) != 2 || !slices.Contains(c.Done, merged) || !slices.Contains(c.Done, closed) {
		t.Errorf("open %+v, done %+v", c.Worktrees, c.Done)
	}
}

func TestAdoptLeavesOpenRowWithMR(t *testing.T) {
	t.Parallel()

	tk, _ := existingCard(t, glMR("9", "opened", adoptKey+"-o"))
	row := card.Row{Repo: "x", Branch: adoptKey + "-o", URL: mrBase + "3", State: card.Open}
	setRow(t, tk, &row)

	if got := tk.Adopt(t.Context(), adoptKey); len(got) != 0 {
		t.Fatalf("adopted %+v", got)
	}

	if c := cardOf(t, tk); len(c.Worktrees) != 1 || c.Worktrees[0] != row {
		t.Errorf("rows %+v", c.Worktrees)
	}
}

func TestAdoptBareRowTakesOnlyOpenedMR(t *testing.T) {
	t.Parallel()

	tk, _ := existingCard(t,
		glMR("5", "closed", adoptKey+"-b"), glMR("6", "opened", adoptKey+"-b"), glMR("7", "opened", adoptKey+"-b"),
		glMR("8", "closed", adoptKey+"-d"), glMR("9", "merged", adoptKey+"-d"))
	setRow(t, tk, &card.Row{Repo: "x", Branch: adoptKey + "-b"})
	setRow(t, tk, &card.Row{Repo: "x", Branch: adoptKey + "-d"})

	got := tk.Adopt(t.Context(), adoptKey)
	if len(got) != 1 || got[0] != (Adopted{Repo: "x", Branch: adoptKey + "-b", URL: mrBase + "6", State: card.Open}) {
		t.Fatalf("adopted %+v", got)
	}

	c := cardOf(t, tk)
	if len(c.Worktrees) != 2 || len(c.Done) != 0 {
		t.Errorf("open %+v, done %+v", c.Worktrees, c.Done)
	}

	for _, r := range c.Worktrees {
		if wantURL := map[string]string{adoptKey + "-b": mrBase + "6", adoptKey + "-d": ""}[r.Branch]; r.URL != wantURL {
			t.Errorf("row %+v", r)
		}
	}
}

func TestAdoptSkipsForgottenRow(t *testing.T) {
	t.Parallel()

	tk, dir := existingCard(t, glMR("4", "merged", adoptKey+"-f"))
	setRow(t, tk, &card.Row{Repo: "x", Branch: adoptKey + "-f"})

	if err := tk.ForgetRow(t.Context(), adoptKey, "x", adoptKey+"-f"); err != nil {
		t.Fatal(err)
	}

	if got := tk.Adopt(t.Context(), adoptKey); len(got) != 0 {
		t.Fatalf("adopted %+v", got)
	}

	if c := cardOf(t, tk); len(c.Worktrees)+len(c.Done) != 0 {
		t.Fatalf("rows %+v %+v", c.Worktrees, c.Done)
	}

	addWorktree(t, dir, adoptKey+"-f")

	if got := tk.Adopt(t.Context(), adoptKey); len(got) != 1 || got[0].Branch != adoptKey+"-f" {
		t.Errorf("recreated worktree: adopted %+v", got)
	}
}

func TestAdoptKeepsExistingHold(t *testing.T) {
	t.Parallel()

	tk, dir := existingCard(t)

	if err := tk.SetHold(t.Context(), adoptKey, "mine", "user"); err != nil {
		t.Fatal(err)
	}

	addWorktree(t, dir, adoptKey+"-w")

	if got := tk.Adopt(t.Context(), adoptKey); len(got) != 1 {
		t.Fatalf("adopted %+v", got)
	}

	if hold := holdOf(t, tk); hold != "mine" {
		t.Errorf("hold %q", hold)
	}
}

func TestAdoptLookupFailureChangesNothing(t *testing.T) {
	t.Parallel()

	tk, dir := existingCard(t)
	tk.gitlab = stubGitlab(t, "oops", http.StatusInternalServerError)

	var errs strings.Builder

	tk.stderr = &errs

	addWorktree(t, dir, adoptKey+"-w")

	before := commitCount(t, tk)

	if got := tk.Adopt(t.Context(), adoptKey); len(got) != 0 {
		t.Fatalf("adopted %+v", got)
	}

	if c := cardOf(t, tk); len(c.Worktrees)+len(c.Done) != 0 {
		t.Errorf("rows %+v %+v", c.Worktrees, c.Done)
	}

	if hold := holdOf(t, tk); hold != "" {
		t.Errorf("hold %q", hold)
	}

	if n := commitCount(t, tk); n != before {
		t.Errorf("commits %d, was %d", n, before)
	}

	if !strings.Contains(errs.String(), "look up MRs") {
		t.Errorf("stderr %q", errs.String())
	}
}

func TestAdoptWithoutCardRow(t *testing.T) {
	t.Parallel()

	tk, dir := adoptTasks(t, "["+glMR("3", "opened", adoptKey+"-y")+"]")
	addWorktree(t, dir, adoptKey+"-w")

	if got := tk.Adopt(t.Context(), adoptKey); len(got) != 0 {
		t.Fatalf("adopted %+v", got)
	}

	if _, err := tk.cards.Read(t.Context(), adoptKey); !errors.Is(err, card.ErrNoCard) {
		t.Errorf("card row: %v", err)
	}

	got, err := tk.Check(t.Context(), adoptKey)
	if err != nil || len(got) != 1 || got[0].What != "no card" {
		t.Errorf("check %+v, %v", got, err)
	}
}

func TestAdoptNothingSetsNoHold(t *testing.T) {
	t.Parallel()

	tk, _ := existingCard(t)
	before := commitCount(t, tk)

	if got := tk.Adopt(t.Context(), adoptKey); len(got) != 0 {
		t.Fatalf("adopted %+v", got)
	}

	if hold := holdOf(t, tk); hold != "" {
		t.Errorf("hold %q", hold)
	}

	if n := commitCount(t, tk); n != before {
		t.Errorf("commits %d, was %d", n, before)
	}
}

// linkTasks is a Tasks over a card with nothing to adopt; the GitLab stub answers an MR lookup with mrs[iid].
func linkTasks(t *testing.T, mrs map[string]string) *Tasks {
	t.Helper()

	tk, _ := existingCard(t)

	rt := stubTransport(func(r *http.Request) (*http.Response, error) {
		rec := httptest.NewRecorder()

		if _, iid, _ := strings.Cut(r.URL.Path, "/merge_requests/"); mrs[iid] != "" {
			_, _ = rec.WriteString(mrs[iid])
		} else {
			rec.WriteHeader(http.StatusNotFound)
		}

		return rec.Result(), nil
	})

	tk.gitlab = gitlab.NewWithHTTP(&gitlab.Config{Host: "gl.test", TokenCommand: []string{"echo", "t"}}, &http.Client{Transport: rt})

	return tk
}

func adoptEvents(t *testing.T, tk *Tasks) int {
	t.Helper()

	events, err := journal.List(t.Context(), tk.db, &journal.Query{Task: adoptKey, Kinds: []string{"adopt"}})
	if err != nil {
		t.Fatal(err)
	}

	return len(events)
}

func TestLinkMRFilesRows(t *testing.T) {
	t.Parallel()

	tk := linkTasks(t, map[string]string{
		"3": glMR("3", "opened", adoptKey+"-y"), "4": glMR("4", "merged", adoptKey+"-m"), "5": glMR("5", "opened", adoptKey+"-w"),
	})
	ctx := t.Context()

	got, err := tk.LinkMR(ctx, adoptKey, "x", adoptKey+"-y", mrBase+"3")
	if want := (Adopted{Repo: "x", Branch: adoptKey + "-y", URL: mrBase + "3", State: card.Open}); err != nil || got != want {
		t.Fatalf("opened: %+v, %v", got, err)
	}

	if _, err = tk.LinkMR(ctx, adoptKey, "x", adoptKey+"-m", mrBase+"4"); err != nil {
		t.Fatal(err)
	}

	setRow(t, tk, &card.Row{Repo: "x", Branch: adoptKey + "-w"})

	if _, err = tk.LinkMR(ctx, adoptKey, "x", adoptKey+"-w", mrBase+"5"); err != nil {
		t.Fatal(err)
	}

	checkLinkedRows(t, tk)

	if hold := holdOf(t, tk); hold != "" {
		t.Errorf("hold %q", hold)
	}
}

func checkLinkedRows(t *testing.T, tk *Tasks) {
	t.Helper()

	c := cardOf(t, tk)
	open := card.Row{Repo: "x", Branch: adoptKey + "-y", URL: mrBase + "3", State: card.Open}
	bare := card.Row{Repo: "x", Branch: adoptKey + "-w", URL: mrBase + "5", State: card.Open}

	if len(c.Worktrees) != 2 || !slices.Contains(c.Worktrees, open) || !slices.Contains(c.Worktrees, bare) {
		t.Errorf("open rows %+v", c.Worktrees)
	}

	if len(c.Done) != 1 || !mergedRow(&c.Done[0], "sha4") {
		t.Errorf("done rows %+v", c.Done)
	}
}

func TestLinkMRRefuses(t *testing.T) {
	t.Parallel()

	tk := linkTasks(t, map[string]string{
		"3": glMR("3", "opened", adoptKey+"-y"),
		"6": `{"web_url":"https://gl.test/g/other/-/merge_requests/6","state":"opened","source_branch":"` + adoptKey + `-y"}`,
		"9": glMR("9", "locked", adoptKey+"-y"),
	})
	ctx := t.Context()
	other := card.Row{Repo: "x", Branch: adoptKey + "-o", URL: mrBase + "1", State: card.Open}

	setRow(t, tk, &other)

	for _, c := range [][3]string{
		{"other branch", adoptKey + "-z", mrBase + "3"},
		{"other project", adoptKey + "-y", "https://gl.test/g/other/-/merge_requests/6"},
		{"locked MR", adoptKey + "-y", mrBase + "9"},
		{"row holds MR", adoptKey + "-o", mrBase + "3"},
		{"MR not on the forge", adoptKey + "-y", mrBase + "7"},
	} {
		if _, err := tk.LinkMR(ctx, adoptKey, "x", c[1], c[2]); err == nil {
			t.Errorf("%s: linked", c[0])
		}
	}

	if _, err := tk.LinkMR(ctx, adoptKey, "x", adoptKey+"-z", mrBase+"3"); !errors.Is(err, ErrLink) {
		t.Errorf("branch: %v", err)
	}

	if c := cardOf(t, tk); len(c.Worktrees) != 1 || c.Worktrees[0] != other || len(c.Done) != 0 {
		t.Errorf("rows %+v %+v", c.Worktrees, c.Done)
	}

	if _, err := tk.LinkMR(ctx, "NOTASK-b-2", "x", adoptKey+"-y", mrBase+"3"); !errors.Is(err, card.ErrNoCard) {
		t.Errorf("no card: %v", err)
	}

	tk.gitlab = nil

	if _, err := tk.LinkMR(ctx, adoptKey, "x", adoptKey+"-y", mrBase+"3"); !errors.Is(err, ErrNoGitlab) {
		t.Errorf("no client: %v", err)
	}
}

func TestLinkMRTwiceChangesNothing(t *testing.T) {
	t.Parallel()

	tk := linkTasks(t, map[string]string{"3": glMR("3", "opened", adoptKey+"-y")})
	ctx := t.Context()

	first, err := tk.LinkMR(ctx, adoptKey, "x", adoptKey+"-y", mrBase+"3")
	if err != nil {
		t.Fatal(err)
	}

	commits := commitCount(t, tk)

	second, err := tk.LinkMR(ctx, adoptKey, "x", adoptKey+"-y", mrBase+"3")
	if err != nil || second != first {
		t.Errorf("second %+v, %v", second, err)
	}

	if n := commitCount(t, tk); n != commits {
		t.Errorf("commits %d, was %d", n, commits)
	}

	if n := adoptEvents(t, tk); n != 1 {
		t.Errorf("%d adopt entries", n)
	}
}

func TestLinkMRAfterForgetFilesRowAgain(t *testing.T) {
	t.Parallel()

	tk := linkTasks(t, map[string]string{"3": glMR("3", "opened", adoptKey+"-y")})
	ctx := t.Context()

	if _, err := tk.LinkMR(ctx, adoptKey, "x", adoptKey+"-y", mrBase+"3"); err != nil {
		t.Fatal(err)
	}

	if err := tk.ForgetRow(ctx, adoptKey, "x", adoptKey+"-y"); err != nil {
		t.Fatal(err)
	}

	if c := cardOf(t, tk); len(c.Worktrees)+len(c.Done) != 0 {
		t.Fatalf("rows %+v %+v", c.Worktrees, c.Done)
	}

	if _, err := tk.LinkMR(ctx, adoptKey, "x", adoptKey+"-y", mrBase+"3"); err != nil {
		t.Fatal(err)
	}

	if c := cardOf(t, tk); len(c.Worktrees) != 1 {
		t.Errorf("rows %+v", c.Worktrees)
	}

	if n := adoptEvents(t, tk); n != 2 {
		t.Errorf("%d adopt entries", n)
	}
}
