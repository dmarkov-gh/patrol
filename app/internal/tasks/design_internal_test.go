package tasks

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/paths"
	"patrol/internal/store/storetest"
	"patrol/internal/tracker"
)

func spec(name string, after ...string) tracker.PartSpec {
	return tracker.PartSpec{Name: name, Repo: "svc/api", Branch: "K-1-" + name, Title: "Do " + name, Items: []string{"x"},
		DoneWhen: []string{"y"}, Size: tracker.SizeS, After: after}
}

func TestDesignValidate(t *testing.T) {
	t.Parallel()

	for name, raw := range map[string]string{
		"unknown field":   `{"parts": [], "notes": "x"}`,
		"no parts":        `{"parts": []}`,
		"no done_when":    `{"parts": [{"name": "a", "repo": "svc/api", "branch": "b", "title": "A", "items": ["x"], "size": "S"}]}`,
		"waits for self":  `{"parts": [{"name": "a", "repo": "svc/api", "branch": "b", "title": "A", "items": ["x"], "done_when": ["y"], "size": "S", "after": ["a"]}]}`,
		"parts and tasks": `{"parts": [], "tasks": [{"name": "a", "summary": "A", "description": "x"}]}`,
		"task twice":      `{"tasks": [{"name": "a", "summary": "A", "description": "x"}, {"name": "a", "summary": "B", "description": "y"}]}`,
		"empty summary":   `{"tasks": [{"name": "a", "summary": " ", "description": "x"}]}`,
		"task repo":       `{"tasks": [{"name": "a", "summary": "A", "description": "x", "repo": "svc/api"}]}`,
	} {
		if _, err := ParseDesign([]byte(raw)); !errors.Is(err, ErrDesign) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if d, err := ParseDesign([]byte(`{"tasks": [{"name": "api", "summary": "API", "description": "x"},
		{"name": "ui", "summary": "UI", "description": "y", "after": ["api"]}]}`)); err != nil || len(d.Tasks) != 2 || d.Parts != nil {
		t.Errorf("tasks design: %v %+v", err, d)
	}

	d, err := ParseDesign([]byte(`{"parts": [{"name": "a", "repo": "svc/api", "branch": "b", "title": "A", "items": ["x"],
		"done_when": ["y"], "size": "S"}, {"name": "c", "repo": "svc/api", "branch": "c", "title": "C", "items": ["x"],
		"done_when": ["y"], "size": "S", "team_review": false}]}`))
	if err != nil || *d.Parts[0].TeamReview != true || *d.Parts[1].TeamReview != false {
		t.Errorf("team_review defaults: %v %+v", err, d)
	}

	open := []tracker.Item{
		{ID: 1, Kind: tracker.KindPart, Name: "api", Repo: "svc/api", Branch: "K-1-api", State: tracker.StateWorking, MR: "https://g/-/merge_requests/1"},
		{ID: 2, Kind: tracker.KindPart, Name: "old", Repo: "svc/api", Branch: "K-1-old", State: tracker.StateWontfix},
		{ID: 3, Kind: tracker.KindPart, Name: "ui", Repo: "svc/api", Branch: "K-1-ui", State: tracker.StateNew},
	}
	specs := map[int64]tracker.PartSpec{1: spec("api"), 3: spec("ui")}
	changed := spec("api")
	changed.Title = "Do more"
	clash := spec("web")
	clash.Branch = "K-1-ui"

	for name, d := range map[string]*Design{
		"a shipped part changes": {Parts: []tracker.PartSpec{changed}},
		"a settled name reused":  {Parts: []tracker.PartSpec{spec("old")}},
		"a taken branch":         {Parts: []tracker.PartSpec{clash}},
		"after a closed part":    {Parts: []tracker.PartSpec{spec("web", "ui")}},
		"after a wontfix part":   {Parts: []tracker.PartSpec{spec("web", "old"), spec("ui")}},
	} {
		if _, err := DiffDesign(d, open, specs); !errors.Is(err, ErrDesign) {
			t.Errorf("%s: %v", name, err)
		}
	}

	checkProposeDesign(t)
}

func TestDiffDesignAdoptedPart(t *testing.T) {
	t.Parallel()

	const mr = "https://g/-/merge_requests/1"

	d := &Design{Parts: []tracker.PartSpec{spec("api")}}

	for name, c := range map[string]struct {
		state tracker.State
		sha   string
		takes bool
	}{
		"new":     {tracker.StateNew, "", true},
		"working": {tracker.StateWorking, "", false},
		"merged":  {tracker.StateNew, "abc", false},
	} {
		parts := []tracker.Item{{ID: 1, Kind: tracker.KindPart, Name: "api", Repo: "svc/api", Branch: "K-1-api",
			State: c.state, MR: mr, SHA: c.sha}}

		diff, err := DiffDesign(d, parts, nil)

		switch {
		case c.takes && (err != nil || len(diff.Amend) != 1 || diff.Amend[0].ID != 1):
			t.Errorf("%s: %v %+v, want the part amended", name, err, diff)
		case !c.takes && (!errors.Is(err, ErrDesign) || !strings.Contains(err.Error(), "has shipped")):
			t.Errorf("%s: %v, want has shipped", name, err)
		}
	}
}

// test is the list of what the test step checks: absent or empty leaves the step off, a string or a blank entry is
// refused. A stored dev_env reads as test, and an unknown field of a part stays refused.
func TestParseDesignTest(t *testing.T) {
	t.Parallel()

	part := func(extra string) string {
		return `{"parts": [{"name": "a", "repo": "svc/api", "branch": "b", "title": "A", "items": ["x"], "done_when": ["y"],
			"size": "S"` + extra + `}]}`
	}

	for name, c := range map[string]struct {
		raw  string
		want []string
	}{
		"a list":     {part(`, "test": ["POST /apps answers 201", "the migration ran"]`), []string{"POST /apps answers 201", "the migration ran"}},
		"absent":     {part(""), nil},
		"empty":      {part(`, "test": []`), nil},
		"padding":    {part(`, "test": ["  a  "]`), []string{"  a  "}},
		"stored":     {part(`, "dev_env": ["POST /apps answers 201"]`), []string{"POST /apps answers 201"}},
		"both named": {part(`, "dev_env": ["old"], "test": ["new"]`), []string{"new"}},
	} {
		d, err := ParseDesign([]byte(c.raw))
		if err != nil || !slices.Equal(d.Parts[0].Test, c.want) {
			t.Errorf("%s: %v %+v", name, err, d)

			continue
		}

		if sh := tracker.DerivePartShape(&d.Parts[0], false, tracker.Bounds{}); sh.Test != (len(c.want) > 0) {
			t.Errorf("%s: shape test %v", name, sh.Test)
		}
	}

	for name, raw := range map[string]string{
		"a string":      part(`, "test": "POST /apps"`),
		"a blank one":   part(`, "test": ["a", "  "]`),
		"an object":     part(`, "test": {"a": 1}`),
		"a stored text": part(`, "dev_env": "POST /apps"`),
		"unknown field": part(`, "tests": ["a"]`),
	} {
		if _, err := ParseDesign([]byte(raw)); !errors.Is(err, ErrDesign) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func checkProposeDesign(t *testing.T) {
	t.Helper()

	root := t.TempDir()
	p := &paths.Paths{Root: root, Repos: filepath.Join(root, "repos"), DB: filepath.Join(root, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	ctx, tk := t.Context(), &Tasks{paths: p, db: db, now: time.Now}
	d := &Design{Parts: []tracker.PartSpec{spec("api")}}

	if _, err = tk.ProposeDesign(ctx, "K-1", d); err == nil || !strings.Contains(err.Error(), "no repo svc/api") {
		t.Fatalf("a missing repo: %v", err)
	}

	if err = os.MkdirAll(filepath.Join(p.Repos, "svc", "api"), 0o755); err != nil {
		t.Fatal(err)
	}

	reserved := spec("api")
	reserved.Branch = "K-1-devkube"

	_, err = tk.ProposeDesign(ctx, "K-1", &Design{Parts: []tracker.PartSpec{reserved}})
	if !errors.Is(err, ErrDesign) || !strings.Contains(err.Error(), reserved.Branch) {
		t.Fatalf("the reserved branch: %v", err)
	}

	if _, err = tk.ProposeDesign(ctx, "K-1", d); !errors.Is(err, ErrDesign) {
		t.Fatalf("no task row: %v", err)
	}

	if _, err = db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	checkPending(t, tk, d)
}

func checkPending(t *testing.T, tk *Tasks, d *Design) {
	t.Helper()

	ctx := t.Context()

	if diff, perr := tk.ProposeDesign(ctx, "K-1", d); perr != nil || len(diff.File) != 1 {
		t.Fatalf("proposed %+v %v", diff, perr)
	}

	if st, serr := tk.Stage(ctx, "K-1"); serr != nil || st != StageDesign {
		t.Fatalf("stage %q %v", st, serr)
	}

	if got, _, perr := tk.PendingDesign(ctx, "K-1"); perr != nil || len(got.Parts) != 1 || got.Parts[0].Name != "api" {
		t.Fatalf("pending %+v %v", got, perr)
	}
}

func partItem(id int64, s *tracker.PartSpec, state tracker.State) tracker.Item {
	return tracker.Item{ID: id, Name: s.Name, Repo: s.Repo, Branch: s.Branch, State: state}
}

// A part's host names a part the design names or keeps, never the part itself.
func TestDesignHostNamesPart(t *testing.T) {
	t.Parallel()

	hosted := func(name, host string) tracker.PartSpec {
		s := spec(name)
		s.Host = host

		return s
	}

	open := []tracker.Item{
		{ID: 1, Kind: tracker.KindPart, Name: "core", Repo: "svc/api", Branch: "K-1-core", State: tracker.StateWorking},
		{ID: 2, Kind: tracker.KindPart, Name: "old", Repo: "svc/api", Branch: "K-1-old", State: tracker.StateWontfix},
	}
	specs := map[int64]tracker.PartSpec{1: spec("core")}

	for name, d := range map[string]*Design{
		"a host of the design": {Parts: []tracker.PartSpec{spec("core2"), hosted("ui", "core2")}},
		"a host kept":          {Parts: []tracker.PartSpec{spec("core"), hosted("ui", "core")}},
	} {
		if _, err := DiffDesign(d, open, specs); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	for name, d := range map[string]*Design{
		"a host nobody names":  {Parts: []tracker.PartSpec{hosted("ui", "nowhere")}},
		"a wontfix host":       {Parts: []tracker.PartSpec{hosted("ui", "old")}},
		"a kept part left out": {Parts: []tracker.PartSpec{hosted("ui", "core")}},
	} {
		if _, err := DiffDesign(d, open, specs); !errors.Is(err, ErrDesign) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}

	raw := `{"parts": [{"name": "ui", "repo": "svc/api", "branch": "b", "title": "A", "items": ["x"], "done_when": ["y"],
		"size": "S", "host": "ui"}]}`
	if _, err := ParseDesign([]byte(raw)); !errors.Is(err, ErrDesign) {
		t.Errorf("a part hosted by itself: %v, want a refusal", err)
	}
}

func TestDiffDesignSkipsDonePartUnchanged(t *testing.T) {
	t.Parallel()

	s := spec("api")
	parts := []tracker.Item{partItem(1, &s, tracker.StateDone)}

	for name, specs := range map[string]map[int64]tracker.PartSpec{"stored": {1: s}, "unstored": {}} {
		diff, err := DiffDesign(&Design{Parts: []tracker.PartSpec{s}}, parts, specs)
		if err != nil || !diff.Empty() {
			t.Errorf("%s: %+v %v", name, diff, err)
		}
	}
}

func TestDiffDesignRefusesChangedDonePart(t *testing.T) {
	t.Parallel()

	s := spec("api")
	changed := s
	changed.Title = "Do more"

	done := []tracker.Item{partItem(1, &s, tracker.StateDone)}
	if _, err := DiffDesign(&Design{Parts: []tracker.PartSpec{changed}}, done, map[int64]tracker.PartSpec{1: s}); !errors.Is(err, ErrDesign) ||
		!strings.Contains(err.Error(), "leave it out or as it is") {
		t.Errorf("a changed done part: %v", err)
	}

	wontfix := []tracker.Item{partItem(1, &s, tracker.StateWontfix)}
	if _, err := DiffDesign(&Design{Parts: []tracker.PartSpec{s}}, wontfix, nil); !errors.Is(err, ErrDesign) ||
		!strings.Contains(err.Error(), "name a new part") {
		t.Errorf("a wontfix part: %v", err)
	}
}

func emptyDesignTasks(t *testing.T) (*Tasks, []tracker.PartSpec) {
	t.Helper()

	root := t.TempDir()
	p := &paths.Paths{Root: root, Repos: filepath.Join(root, "repos"), DB: filepath.Join(root, "patrol.db")}

	db, err := storetest.Open(t, p)
	if err != nil {
		t.Fatal(err)
	}

	if err = os.MkdirAll(filepath.Join(p.Repos, "svc", "api"), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, err = db.ExecContext(t.Context(), `INSERT INTO task (key) VALUES ('K-1')`); err != nil {
		t.Fatal(err)
	}

	return &Tasks{paths: p, db: db, now: time.Now}, []tracker.PartSpec{spec("api"), spec("web")}
}

// An epic design is stored only for a led epic, its after names design tasks or the epic's children, without a cycle.
func TestProposeEpicDesign(t *testing.T) {
	t.Parallel()

	tk, _ := emptyDesignTasks(t)
	tk.paths.Work = filepath.Join(tk.paths.Root, "_work")
	ctx := t.Context()

	if _, err := tk.db.ExecContext(ctx, `INSERT INTO task (key) VALUES ('DEMO-9');
		INSERT INTO jira_epic_child (key, epic, summary, status, mine, rank) VALUES ('DEMO-2', 'DEMO-9', 'old', 'To Do', 0, 0)`); err != nil {
		t.Fatal(err)
	}

	x := func(name string, after ...string) EpicTask {
		return EpicTask{Name: name, Summary: "Do " + name, Description: "d", After: after}
	}
	ok := &Design{Tasks: []EpicTask{x("api", "DEMO-2"), x("ui", "api")}}

	if err := tk.ProposeEpicDesign(ctx, "DEMO-9", ok); !errors.Is(err, ErrDesign) {
		t.Fatalf("no epic card: %v", err)
	}

	file := tk.epicFile("DEMO-9")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(file, []byte("# K-9\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for name, d := range map[string]*Design{
		"after unknown": {Tasks: []EpicTask{x("api", "K-3")}},
		"cycle":         {Tasks: []EpicTask{x("api", "ui"), x("ui", "api")}},
		"parts":         {Parts: []tracker.PartSpec{spec("api")}},
	} {
		if err := tk.ProposeEpicDesign(ctx, "DEMO-9", d); !errors.Is(err, ErrDesign) {
			t.Errorf("%s: %v", name, err)
		}
	}

	if _, err := tk.ProposeDesign(ctx, "DEMO-9", &Design{Parts: []tracker.PartSpec{spec("api")}}); !errors.Is(err, ErrDesign) {
		t.Errorf("parts design on an epic: %v", err)
	}

	if _, err := tk.Ask(ctx, "DEMO-9", "Split?", askOptions); err != nil {
		t.Fatal(err)
	}

	if err := tk.ProposeEpicDesign(ctx, "DEMO-9", ok); err != nil {
		t.Fatal(err)
	}

	checkAskClosed(t, tk, "DEMO-9")

	if st, err := tk.Stage(ctx, "DEMO-9"); err != nil || st != StageDesign {
		t.Fatalf("stage %q %v", st, err)
	}

	if got, diff, err := tk.PendingDesign(ctx, "DEMO-9"); err != nil || len(got.Tasks) != 2 || !diff.Empty() {
		t.Fatalf("pending %+v %+v %v", got, diff, err)
	}
}

func checkAskClosed(t *testing.T, tk *Tasks, key string) {
	t.Helper()

	all, err := tk.Asks(t.Context(), key)
	if err != nil || len(all) != 1 || all[0].AnswerKey != tracker.AnswerClosed {
		t.Errorf("asks %+v %v, want one closed unanswered", all, err)
	}
}

func TestProposeDesignClosesAsk(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	tk, specs := emptyDesignTasks(t)

	if _, err := tk.Ask(ctx, "K-1", "Split?", askOptions); err != nil {
		t.Fatal(err)
	}

	if _, err := tk.ProposeDesign(ctx, "K-1", &Design{Parts: specs[:1]}); err != nil {
		t.Fatal(err)
	}

	checkAskClosed(t, tk, "K-1")
}

func TestProposeEmptyDesignClearsPending(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	tk, specs := emptyDesignTasks(t)

	if _, err := tk.ProposeDesign(ctx, "K-1", &Design{Parts: specs[:1]}); err != nil {
		t.Fatal(err)
	}

	ids, err := tk.partStore().FileParts(ctx, "K-1", "test", specs[:1])
	if err != nil {
		t.Fatal(err)
	}

	if _, err = tk.db.ExecContext(ctx, `UPDATE item SET state = 'done' WHERE id = ?`, ids[0]); err != nil {
		t.Fatal(err)
	}

	diff, err := tk.ProposeDesign(ctx, "K-1", &Design{Parts: specs[:1]})
	if err != nil || !diff.Empty() {
		t.Fatalf("empty design: %+v %v", diff, err)
	}

	if _, _, err = tk.PendingDesign(ctx, "K-1"); !errors.Is(err, ErrNoDesign) {
		t.Errorf("pending: %v", err)
	}

	if st, serr := tk.Stage(ctx, "K-1"); serr != nil || st == StageDesign {
		t.Errorf("stage %q %v", st, serr)
	}
}

func TestPruneDesign(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	tk, specs := emptyDesignTasks(t)

	ids, err := tk.partStore().FileParts(ctx, "K-1", "test", specs)
	if err != nil {
		t.Fatal(err)
	}

	changed := slices.Clone(specs)
	changed[0].Title, changed[1].Title = "Do more", "Do other"

	if _, err = tk.ProposeDesign(ctx, "K-1", &Design{Parts: changed}); err != nil {
		t.Fatal(err)
	}

	closeAndPrune(t, tk, ids[0], "api")

	if d, diff, derr := tk.PendingDesign(ctx, "K-1"); derr != nil || len(d.Parts) != 1 || len(diff.Amend) != 1 {
		t.Fatalf("pruned %+v %+v %v", d, diff, derr)
	}

	closeAndPrune(t, tk, ids[1], "web")

	if _, _, err = tk.PendingDesign(ctx, "K-1"); !errors.Is(err, ErrNoDesign) {
		t.Errorf("pending: %v", err)
	}
}

func closeAndPrune(t *testing.T, tk *Tasks, id int64, want string) {
	t.Helper()

	if _, err := tk.db.ExecContext(t.Context(), `UPDATE item SET state = 'done' WHERE id = ?`, id); err != nil {
		t.Fatal(err)
	}

	if _, _, err := tk.PendingDesign(t.Context(), "K-1"); err != nil {
		t.Fatalf("read before the prune: %v", err)
	}

	dropped, err := tk.PruneDesign(t.Context(), "K-1")
	if err != nil || !slices.Equal(dropped, []string{want}) {
		t.Fatalf("dropped %v %v, want %s", dropped, err, want)
	}
}

func TestProposeEmptyDesignWithoutPendingFails(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	tk, specs := emptyDesignTasks(t)

	ids, err := tk.partStore().FileParts(ctx, "K-1", "test", specs[:1])
	if err != nil {
		t.Fatal(err)
	}

	if _, err = tk.db.ExecContext(ctx, `UPDATE item SET state = 'done' WHERE id = ?`, ids[0]); err != nil {
		t.Fatal(err)
	}

	if _, err = tk.ProposeDesign(ctx, "K-1", &Design{Parts: specs[:1]}); !errors.Is(err, ErrDesign) ||
		!strings.Contains(err.Error(), "it changes no part") {
		t.Errorf("no pending design: %v", err)
	}
}
