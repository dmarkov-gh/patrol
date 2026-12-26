package areaplan

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"patrol/internal/sandboxset"
)

func TestParse(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, text string
		want       File
	}{
		{"free prose", `# speed

State: open; 1 (#4) landed, 2 waits. Closed: nothing yet.

Goal (user, chat #7: "it is
slow"): a check passes in minutes, e.g. in two, or
is not run. The rest is noise.

Goals of others: none.

## What is known

- Waits: not an item's.

## 10. Last

- Change: x.
- Waits: the reading
  of item 2.
- Risk: none.

## 2. Second

Closed: decided against,
no gain.

## 5b. Between

- Change: y.
- State: filed #12

## 11. After

Filed: #13, with 12

` + "```" + `
## 7. In a fence
Waits: nothing
` + "```" + `

## 5. Fifth

- Closed:

## 2. Again

Waits: a repeated number is not read
`, File{State: StateOpen, Goal: "a check passes in minutes, e.g. in two, or is not run", Items: []Entry{
			{N: "2", Title: "Second", Closed: "decided against, no gain."}, {N: "5", Title: "Fifth", Closed: "closed"},
			{N: "5b", Title: "Between", Filed: 12}, {N: "10", Title: "Last", Waits: "the reading of item 2."},
			{N: "11", Title: "After", Filed: 13}}}},
		{"postponed", "State: Postponed, on the user's word.\nGoal: search the logs\n",
			File{State: StatePostponed, Goal: "search the logs"}},
		{"until", "State: postponed\nUntil: #12 lands. Not before.\n", File{State: StatePostponed, Until: "#12 lands"}},
		{"closed", "State: closed\n\nGoal, reworked (user): less. More.\n", File{State: StateClosed, Goal: "less"}},
		{"bare", "# x\n\nState: waits\n\n1. not an item\n\n### 1. Nor this\n", File{State: StateOpen}},
	} {
		if got := Parse(tc.text); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestListSkipsSymlinks(t *testing.T) {
	t.Parallel()

	root := t.TempDir()

	if got, err := List(root); err != nil || len(got) != 0 {
		t.Fatalf("no agents' folder: %+v, %v", got, err)
	}

	write := func(path string) {
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte("Goal: g.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	link := func(to, path string) {
		if err := os.Symlink(filepath.Join(root, to), filepath.Join(root, path)); err != nil {
			t.Fatal(err)
		}
	}

	write(sandboxset.PlansDir("guard") + "/real.md")
	write(sandboxset.PlansDir("guard") + "/Not A Slug.md")
	write("elsewhere/plans/out.md")
	write(sandboxset.AgentDir("keeper") + "/notes.md")
	link("elsewhere/plans/out.md", sandboxset.PlansDir("guard")+"/linked.md")
	link("elsewhere/plans", sandboxset.PlansDir("keeper"))
	link("elsewhere", sandboxset.AgentDir("scribe"))

	got, err := List(root)
	if err != nil || len(got) != 1 || got[0].Agent != "guard" || got[0].Slug != "real" || got[0].Goal != "g" || got[0].Modified.IsZero() {
		t.Errorf("plans %+v, %v, want guard's real alone", got, err)
	}
}
