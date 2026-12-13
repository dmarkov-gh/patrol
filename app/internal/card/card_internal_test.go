package card

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

func newCards(t *testing.T) *Cards {
	t.Helper()

	dir := t.TempDir()
	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	return New(&Config{Tracker: tasktracker.Settings{Site: "https://x"}}, p, db)
}

// A merged row leaves the table for the Merged line on the next load.
func TestMergedRow(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	ctx := t.Context()

	err := s.Create(ctx, &Card{Key: "DEMO-1", Title: "Title", Worktrees: []Row{
		{Repo: "gitlab/x/pictures", Branch: "DEMO-1", URL: "https://gitlab.example/x/pictures/-/merge_requests/5", State: Open},
		{Repo: "gitlab/demo/deploy", Branch: "DEMO-1-a", State: Open},
	}}, "Goal line.\n\n## Next\n\n- [ ] rollout: prod pictures\n")
	if err != nil {
		t.Fatal(err)
	}

	cards, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}

	checkOpenCard(t, cards)

	err = s.SetRow(ctx, "DEMO-1", &Row{Repo: "gitlab/x/pictures", Branch: "DEMO-1", State: Merged})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}

	second, _ := os.ReadFile(s.File("DEMO-1"))
	if !strings.Contains(string(second), "[!5](") || strings.Contains(string(second), "| `gitlab/x/pictures`") {
		t.Errorf("merged row not on the Merged line:\n%s", second)
	}
}

// The repo table has Repo, Branch and MR columns only.
func TestRepoTableHasNoNoteColumn(t *testing.T) {
	t.Parallel()
	s := newCards(t)

	err := s.Create(t.Context(), &Card{Key: "DEMO-3", Title: "T", Worktrees: []Row{
		{Repo: "gitlab/x/pictures", Branch: "DEMO-3", URL: "https://gitlab.example/x/pictures/-/merge_requests/7", State: Open},
	}}, "Goal.\n")
	if err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(s.File("DEMO-3"))
	if err != nil {
		t.Fatal(err)
	}

	text := string(data)
	if !strings.Contains(text, "| Repo | Branch | MR |\n|---|---|---|\n| `gitlab/x/pictures` | `DEMO-3` | ") || strings.Contains(text, "Note |") {
		t.Errorf("repo table\n%s", text)
	}
}

func checkOpenCard(t *testing.T, cards []Card) {
	t.Helper()

	if len(cards) != 1 || len(cards[0].Rows) != 1 || len(cards[0].Worktrees) != 2 || len(cards[0].Rollouts) != 1 || cards[0].Rollouts[0].Service != "pictures" {
		t.Fatalf("cards %+v", cards)
	}
}

func TestKeyOfBranch(t *testing.T) {
	t.Parallel()

	cards := []Card{{Key: "DEMO-1"}, {Key: "DEMO-11"}, {Key: "NOTASK-a"}, {Key: "NOTASK-a-b"}}

	for branch, want := range map[string]string{
		"DEMO-11-minio": "DEMO-11", "DEMO-1": "DEMO-1", "DEMO-111": "", "NOTASK-a-b-c": "NOTASK-a-b", "main": "",
	} {
		if got := KeyOfBranch(cards, branch); got != want {
			t.Errorf("%s: %q, want %q", branch, got, want)
		}
	}
}

func writeCardFile(t *testing.T, s *Cards, key, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(s.File(key)), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(s.File(key), []byte(text), 0o600); err != nil { //nolint:gosec // a test's temp dir
		t.Fatal(err)
	}
}

func TestCreateKeepsExistingProse(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	prose := "\nMy goal.\n\n## Scope\n\nIn: x\n"
	writeCardFile(t, s, "A-1", "# A-1 — Old\n\n| | |\n"+End+"\n"+prose)

	if err := s.Create(t.Context(), &Card{Key: "A-1", Title: "New"}, "ignored\n"); err != nil {
		t.Fatal(err)
	}

	got, err := s.Prose("A-1")
	if err != nil || got != prose {
		t.Errorf("prose %q, %v", got, err)
	}

	c, err := s.Read(t.Context(), "A-1")
	if err != nil || c.Title != "New" {
		t.Errorf("card %+v, %v", c, err)
	}

	data, _ := os.ReadFile(s.File("A-1"))
	if !strings.HasPrefix(string(data), "# [A-1](https://x/browse/A-1) — New\n") {
		t.Errorf("header\n%s", data)
	}
}

func TestCreateOverForgottenCard(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	ctx := t.Context()

	if err := s.Create(ctx, &Card{Key: "A-1", Title: "T"}, "goal\n"); err != nil {
		t.Fatal(err)
	}

	want, _ := s.Prose("A-1")

	if err := s.Forget(ctx, "A-1"); err != nil {
		t.Fatal(err)
	}

	if err := s.Create(ctx, &Card{Key: "A-1", Title: "T"}, "ignored\n"); err != nil {
		t.Fatal(err)
	}

	if got, _ := s.Prose("A-1"); got != want {
		t.Errorf("prose %q, want %q", got, want)
	}

	if _, err := s.Read(ctx, "A-1"); err != nil {
		t.Error(err)
	}
}

func TestCreateOverFileWithoutMarker(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	writeCardFile(t, s, "A-1", "just text\n")

	if err := s.Create(t.Context(), &Card{Key: "A-1", Title: "T"}, "ignored\n"); err != nil {
		t.Fatal(err)
	}

	got, err := s.Prose("A-1")
	if err != nil || got != "\njust text\n" {
		t.Errorf("prose %q, %v", got, err)
	}
}

func TestCreateRefusesCardRow(t *testing.T) {
	t.Parallel()
	s := newCards(t)

	if err := s.Create(t.Context(), &Card{Key: "A-1", Title: "T"}, "goal\n"); err != nil {
		t.Fatal(err)
	}

	before, _ := os.ReadFile(s.File("A-1"))

	err := s.Create(t.Context(), &Card{Key: "A-1", Title: "Other"}, "other\n")
	if err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("err %v", err)
	}

	after, _ := os.ReadFile(s.File("A-1"))
	if !bytes.Equal(before, after) {
		t.Errorf("file changed\n%s", after)
	}
}

// Renders from separate Cards on one dir keep the prose and leave no temp file.
func TestRenderConcurrentKeepsProse(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	ctx := t.Context()
	prose := "\nGoal.\n\n## Scope\n\nIn: x\n"

	if err := s.Create(ctx, &Card{Key: "A-1", Title: "T"}, prose); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup

	errs := make(chan error, 8)

	for range 8 {
		other := New(&Config{Tracker: tasktracker.Settings{Site: "https://x"}}, s.paths, s.db)

		wg.Go(func() {
			for range 5 {
				if err := other.Render(ctx, "A-1"); err != nil {
					errs <- err

					return
				}
			}
		})
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		t.Error(err)
	}

	if got, err := s.Prose("A-1"); err != nil || got != prose {
		t.Errorf("prose %q, %v", got, err)
	}

	checkNoStrayFiles(t, filepath.Dir(s.File("A-1")))
}

func checkNoStrayFiles(t *testing.T, dir string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range entries {
		if e.Name() != "task.md" && e.Name() != ".task.lock" {
			t.Errorf("stray file %s", e.Name())
		}
	}
}

// A prose edit between render's read and its check is read again, not overwritten.
func TestRenderRetriesWhenProseChanges(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	ctx := t.Context()

	if err := s.Create(ctx, &Card{Key: "A-1", Title: "T"}, "old\n"); err != nil {
		t.Fatal(err)
	}

	edited := false
	s.beforeVerify = func() {
		if edited {
			return
		}

		edited = true

		data, _ := os.ReadFile(s.File("A-1"))
		if err := os.WriteFile(s.File("A-1"), []byte(strings.Replace(string(data), "old", "new", 1)), 0o600); err != nil { //nolint:gosec // test temp path
			t.Error(err)
		}
	}

	if err := s.Render(ctx, "A-1"); err != nil {
		t.Fatal(err)
	}

	if got, _ := s.Prose("A-1"); !strings.Contains(got, "new") {
		t.Errorf("prose %q lost the edit", got)
	}
}

func TestTitleOf(t *testing.T) {
	t.Parallel()

	for text, want := range map[string]string{
		"# A-1 — Fix it\n\nbody":                       "Fix it",
		"# [A-1](https://x/browse/A-1) — Fix it\nrest": "Fix it",
		"# A-1\nbody — not a title":                    "",
		"no header — here":                             "",
		"":                                             "",
	} {
		if got := TitleOf(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
}

// A known card whose file lost the header keeps its rows and gets the header back above its whole text.
func TestLostMarker(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	ctx := t.Context()

	err := s.Create(ctx, &Card{Key: "A-1", Title: "t", Worktrees: []Row{{Repo: "x", Branch: "A-1", URL: "https://g/x/-/merge_requests/1"}}}, "goal\n")
	if err != nil {
		t.Fatal(err)
	}

	if werr := os.WriteFile(s.File("A-1"), []byte("rewritten goal\n\n## Next\n"), 0o600); werr != nil {
		t.Fatal(werr)
	}

	cards, err := s.Load(ctx)
	if err != nil || len(cards) != 1 || len(cards[0].Rows) != 1 || cards[0].Title != "t" {
		t.Fatalf("cards %+v %v", cards, err)
	}

	data, _ := os.ReadFile(s.File("A-1"))
	if !strings.Contains(string(data), End+"\n\nrewritten goal\n") || !strings.Contains(string(data), "merge_requests/1") {
		t.Errorf("card\n%s", data)
	}
}

func TestRolloutItemKeepsItsIndentedLines(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	ctx := t.Context()

	prose := "Goal.\n\n## Next\n\n- [ ] rollout: prod pictures — logs on,\n  no timeouts.\n- [ ] other\n"
	if err := s.Create(ctx, &Card{Key: "DEMO-2", Title: "T"}, prose); err != nil {
		t.Fatal(err)
	}

	cards, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(cards) != 1 || len(cards[0].Rollouts) != 1 || cards[0].Rollouts[0].Text != "logs on, no timeouts." {
		t.Fatalf("cards %+v", cards)
	}

	data, _ := os.ReadFile(s.File("DEMO-2"))
	head, rest, _ := strings.Cut(string(data), End+"\n")

	if !strings.Contains(head, "\n## Next\n\n- [ ] rollout: prod pictures — logs on, no timeouts. (#1)\n- [ ] other (#2)\n") {
		t.Errorf("header\n%s", head)
	}

	if strings.Contains(rest, "Next") || !strings.Contains(rest, "Goal.") {
		t.Errorf("prose\n%s", rest)
	}
}

// Scope drifts from Jira only when its own text changes.
func TestJiraDriftFollowsScope(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	ctx := t.Context()

	c := Card{Key: "DEMO-1", Title: "t", Status: "In Progress"}
	if err := s.Create(ctx, &c, "goal\n\n## Scope\n\nIn: a\n\n## Next\n\n- [ ] x\n"); err != nil {
		t.Fatal(err)
	}

	if err := s.JiraSynced(ctx, "DEMO-1"); err != nil {
		t.Fatal(err)
	}

	read := func() *Card {
		t.Helper()

		c, err := s.Read(ctx, "DEMO-1")
		if err != nil {
			t.Fatal(err)
		}

		return &c
	}

	if s.JiraDrift(read()) {
		t.Fatal("drift right after sync")
	}

	data, _ := os.ReadFile(s.File("DEMO-1"))
	if err := os.WriteFile(s.File("DEMO-1"), []byte(strings.Replace(string(data), "- [ ] x", "- [ ] y", 1)), 0o600); err != nil { //nolint:gosec // test temp path
		t.Fatal(err)
	}

	if s.JiraDrift(read()) {
		t.Fatal("drift on a Next edit")
	}

	data, _ = os.ReadFile(s.File("DEMO-1"))
	if err := os.WriteFile(s.File("DEMO-1"), []byte(strings.Replace(string(data), "In: a", "In: b", 1)), 0o600); err != nil { //nolint:gosec // test temp path
		t.Fatal(err)
	}

	if !s.JiraDrift(read()) {
		t.Fatal("no drift on a Scope edit")
	}

	if s.JiraDrift(&Card{Key: "NOTASK-x"}) {
		t.Fatal("NOTASK drifts")
	}
}

func TestRolloutItemPart(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	ctx := t.Context()

	prose := "Goal.\n\n## Next\n\n- [ ] rollout: stage pictures (api) — A\n- [ ] rollout: prod pictures — B\n" +
		"- [ ] rollout: stage pictures (sys.configs) — C\n"
	if err := s.Create(ctx, &Card{Key: "DEMO-3", Title: "T"}, prose); err != nil {
		t.Fatal(err)
	}

	cards, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}

	want := []RolloutItem{
		{ID: 1, Env: "stage", Service: "pictures", Part: "api", Text: "A"},
		{ID: 2, Env: "prod", Service: "pictures", Text: "B"},
		{ID: 3, Env: "stage", Service: "pictures", Part: "sys.configs", Text: "C"},
	}
	if len(cards) != 1 || !slices.Equal(cards[0].Rollouts, want) {
		t.Fatalf("cards %+v", cards)
	}
}

// Rows are the task's part items: a row files a part, its MR and merge go on the item, and a closed MR reads wontfix.
func TestCardRowsAreParts(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	ctx := t.Context()
	mr := "https://gitlab.example/x/pictures/-/merge_requests/5"

	if err := s.Create(ctx, &Card{Key: "DEMO-1", Title: "Title"}, "Goal.\n"); err != nil {
		t.Fatal(err)
	}

	setRows(t, s, Row{Repo: "x/pictures", Branch: "DEMO-1-api", URL: mr}, Row{Repo: "x/charts", Branch: "DEMO-1"},
		Row{Repo: "x/pictures", Branch: "DEMO-1-api", State: Merged, MergeSHA: "abc"}, Row{Repo: "x/charts", Branch: "DEMO-1", State: Closed})

	want := "part api x/pictures " + mr + " abc done | part charts x/charts   wontfix"
	if got := partLines(t, s); got != want {
		t.Errorf("parts\n got %s\nwant %s", got, want)
	}

	if p, err := s.parts.ByMR(ctx, mr); err != nil || p.Name != "api" {
		t.Errorf("by MR %+v, %v", p, err)
	}

	if got := rowLines(t, s); got != "done: merged x/pictures, closed x/charts" {
		t.Errorf("rows %s", got)
	}

	setRows(t, s, Row{Repo: "x/charts", Branch: "DEMO-1"})

	if got := rowLines(t, s); got != "open x/charts done: merged x/pictures" {
		t.Errorf("reopened rows %s", got)
	}

	if err := s.Forget(ctx, "DEMO-1"); err != nil {
		t.Fatal(err)
	}

	if got := partLines(t, s); got != "" {
		t.Errorf("parts after forget %s", got)
	}
}

// A merged row on a new branch files a part with no spec, which settles done with the merge commit.
func TestMergedRowOnNewBranchSettlesPart(t *testing.T) {
	t.Parallel()
	s := newCards(t)

	if err := s.Create(t.Context(), &Card{Key: "DEMO-1", Title: "Title"}, "Goal.\n"); err != nil {
		t.Fatal(err)
	}

	setRows(t, s, Row{Repo: "x/pictures", Branch: "DEMO-1-api", State: Merged, MergeSHA: "abc"})

	if got, want := partLines(t, s), "part api x/pictures  abc done"; got != want {
		t.Errorf("parts\n got %s\nwant %s", got, want)
	}

	if got := rowLines(t, s); got != "done: merged x/pictures" {
		t.Errorf("rows %s", got)
	}
}

func setRows(t *testing.T, s *Cards, rows ...Row) {
	t.Helper()

	for k := range rows {
		if err := s.SetRow(t.Context(), "DEMO-1", &rows[k]); err != nil {
			t.Fatal(err)
		}
	}
}

func partLines(t *testing.T, s *Cards) string {
	t.Helper()

	parts, err := s.parts.Parts(t.Context(), "DEMO-1")
	if err != nil {
		t.Fatal(err)
	}

	lines := make([]string, 0, len(parts))
	for k := range parts {
		p := &parts[k]
		lines = append(lines, strings.Join([]string{string(p.Kind), p.Name, p.Repo, p.MR, p.SHA, string(p.State)}, " "))
	}

	return strings.Join(lines, " | ")
}

// Load moves a card's prose Next into the table once; a Next section written later stays prose.
func TestRepairImportsNextOnce(t *testing.T) {
	t.Parallel()
	s := newCards(t)
	ctx := t.Context()

	prose := "Goal.\n\n## Next\n\n- [ ] open one\n  more words\n- [x] ticked one\n\n## Done\n\nnothing\n"
	if err := s.Create(ctx, &Card{Key: "DEMO-4", Title: "T"}, prose); err != nil {
		t.Fatal(err)
	}

	cards, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}

	items := cards[0].Items
	if len(items) != 2 || items[0].Text != "open one more words" || items[0].State != "open" ||
		items[1].State != "done" || items[1].ClosedBy != "planner" {
		t.Fatalf("items %+v", items)
	}

	data, _ := os.ReadFile(s.File("DEMO-4"))
	if !strings.Contains(string(data), "- [ ] open one more words (#1)\n- [x] ticked one (#2)\n"+End+"\n") ||
		!strings.Contains(string(data), "Goal.\n\n## Done\n\nnothing\n") {
		t.Errorf("card\n%s", data)
	}

	writeCardFile(t, s, "DEMO-4", string(data)+"\n## Next\n\n- [ ] later\n")

	cards, err = s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(cards[0].Items) != 2 {
		t.Errorf("a later prose Next was imported: %+v", cards[0].Items)
	}
}

func rowLines(t *testing.T, s *Cards) string {
	t.Helper()

	c, err := s.Read(t.Context(), "DEMO-1")
	if err != nil {
		t.Fatal(err)
	}

	open, done := make([]string, 0, len(c.Worktrees)), make([]string, 0, len(c.Done))
	for _, r := range c.Worktrees {
		open = append(open, r.State+" "+r.Repo)
	}

	for _, r := range c.Done {
		done = append(done, r.State+" "+r.Repo)
	}

	return strings.TrimSpace(strings.Join(open, ", ") + " done: " + strings.Join(done, ", "))
}
