package tasks

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/card"
	"patrol/internal/paths"
	"patrol/internal/session"
	"patrol/internal/store/storetest"
	"patrol/internal/tasktracker"
)

var errEpicDown = errors.New("jira down")

// epicTracker answers my open issues, the types of cardless ones and the epics it holds; others fail the read.
type epicTracker struct {
	open  []tasktracker.Task
	epics map[string]*tasktracker.Epic
	read  []string
}

func (f *epicTracker) Me(context.Context) (string, error) { return "Me", nil }

func (f *epicTracker) Get(context.Context, string) (*tasktracker.Detail, error) {
	return nil, errEpicDown
}

func (f *epicTracker) Text(context.Context, string) (string, error) { return "", errEpicDown }

func (f *epicTracker) Search(_ context.Context, query string, _ int) ([]tasktracker.Task, error) {
	if strings.HasPrefix(query, "key in") {
		return nil, nil
	}

	return f.open, nil
}

func (f *epicTracker) Type(_ context.Context, key string) (name string, epic bool, err error) {
	return "Epic", strings.HasSuffix(key, "0"), nil
}

func (f *epicTracker) Status(context.Context, string) (string, error) { return "", errEpicDown }

func (f *epicTracker) Transition(context.Context, string, string) error { return errEpicDown }

func (f *epicTracker) Transitions(context.Context, string) (string, error) { return "", errEpicDown }

func (f *epicTracker) Epic(_ context.Context, key string) (*tasktracker.Epic, error) {
	f.read = append(f.read, key)

	if e, ok := f.epics[key]; ok {
		return e, nil
	}

	return nil, errEpicDown
}

// cardRow is the cells of the epic card's table row for key, split on " | ".
func cardRow(t *testing.T, file, key string) []string {
	t.Helper()

	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}

	for l := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(l, "| "+key+" ") {
			return strings.Split(l, " | ")
		}
	}

	t.Fatalf("card has no %s row:\n%s", key, data)

	return nil
}

// wantEpics checks the epic key and title of each task in want.
func wantEpics(t *testing.T, byKey map[string]Task, want map[string][2]string) {
	t.Helper()

	for key, w := range want {
		if x := byKey[key]; [2]string{x.EpicKey, x.EpicTitle} != w {
			t.Fatalf("%s epic = %q %q, want %q", key, x.EpicKey, x.EpicTitle, w)
		}
	}
}

// A carded epic is read with its children, cached and its card rewritten with the notes kept; an assigned epic without
// a card is not led; a failed read keeps the cached children and returns the error.
func TestRefreshJiraLeadsEpics(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	p := &paths.Paths{Root: dir, Work: filepath.Join(dir, "_work"), Run: filepath.Join(dir, ".run"), Repos: filepath.Join(dir, "repos"), DB: filepath.Join(dir, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	st := tasktracker.Statuses{Done: []string{"Finished"}}
	st.Defaults()

	f := &epicTracker{
		open: []tasktracker.Task{
			{Key: "DEMO-20", Status: "To Do", Summary: "assigned epic"},
			{Key: "DEMO-21", Status: "To Do", Summary: "cardless", EpicKey: "DEMO-10", EpicSummary: "Move core"},
			{Key: "DEMO-22", Status: "To Do", Summary: "carded"},
		},
		epics: map[string]*tasktracker.Epic{"DEMO-10": {
			Task: tasktracker.Task{Key: "DEMO-10", Status: "In Progress", Summary: "Move core"}, Type: "Epic",
			Children: []tasktracker.Child{
				{Key: "DEMO-11", Status: "In Progress", Summary: "mine", Assignee: "Me", Mine: true},
				{Key: "DEMO-12", Status: "To Do", Summary: "nobody's", Blockers: []tasktracker.Task{{Key: "DEMO-11", Status: "In Progress"}}},
				{Key: "DEMO-13", Status: "Finished", Summary: "done"},
			},
		}},
	}

	tk := New(p, db, session.New(p, db), nil, card.New(&card.Config{Tracker: tasktracker.Settings{Statuses: st}}, p, db))
	tk.SetTaskTracker(f)

	ctx := t.Context()
	if cerr := tk.cards.Create(ctx, &card.Card{Key: "DEMO-22", Status: "To Do", Epic: "DEMO-40", EpicTitle: "From the card"}, ""); cerr != nil {
		t.Fatal(cerr)
	}

	epicCard := func(key, text string) string {
		file := tk.epicFile(key)
		if merr := os.MkdirAll(filepath.Dir(file), dirMode); merr != nil {
			t.Fatal(merr)
		}

		if werr := os.WriteFile(file, []byte(text), fileMode); werr != nil {
			t.Fatal(werr)
		}

		return file
	}
	file := epicCard("DEMO-10", "# DEMO-10\n\n## Tasks\n\n| Task | Card | Note |\n|---|---|---|\n| DEMO-12 nobody's |  | waits for the API |\n\nReleased: \n")

	if err = tk.RefreshJira(ctx); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(f.read, []string{"DEMO-10"}) {
		t.Fatalf("epics read %q, want only the carded one", f.read)
	}

	if cells, want := cardRow(t, file, "DEMO-12"), []string{"| DEMO-12 nobody's", "—", "To Do", "DEMO-11", "", "waits for the API |"}; !slices.Equal(cells, want) {
		t.Fatalf("DEMO-12 row %q, want %q", cells, want)
	}

	list, err := tk.List(ctx)
	if err != nil {
		t.Fatal(err)
	}

	byKey := map[string]Task{}
	for _, x := range list {
		byKey[x.Key] = x
	}

	wantEpics(t, byKey, map[string][2]string{"DEMO-21": {"DEMO-10", "Move core"}, "DEMO-22": {"DEMO-40", "From the card"}})

	e := byKey["DEMO-10"]
	if !e.Epic || !e.Led || len(e.Children) != 3 || !e.Children[0].Mine || !slices.Equal(e.Children[1].BlockedBy, []string{"DEMO-11"}) {
		t.Fatalf("led epic = %+v", e)
	}

	if a := byKey["DEMO-20"]; !a.Epic || a.Led {
		t.Fatalf("assigned epic without a card = %+v", a)
	}

	epicCard("DEMO-30", "# DEMO-30\n")
	delete(f.epics, "DEMO-10")

	if err = tk.RefreshJira(ctx); !errors.Is(err, errEpicDown) {
		t.Fatalf("failed read: %v", err)
	}

	children, err := tk.epicChildren(ctx)
	if err != nil || len(children["DEMO-10"]) != 3 {
		t.Fatalf("children after a failed read = %+v, %v", children, err)
	}
}
