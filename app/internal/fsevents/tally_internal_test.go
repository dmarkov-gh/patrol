package fsevents

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestTallyByTree(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	target := filepath.Join(tmp, "target")
	link := filepath.Join(tmp, "link")

	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	targetResolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}

	trees := []Tree{
		{Name: "work", Dirs: []string{"/w/_work"}},
		{Name: "lanes", Dirs: []string{"/w/_work/issues/lanes"}},
		{Name: "linked", Dirs: []string{link}},
		{Name: "transcripts", Dirs: []string{"/c/a", "/c/b"}},
		{Name: "empty", Dirs: []string{"/nothing"}},
	}
	tally := NewTally(trees)

	for path, want := range map[string]string{
		"/w/_work/issues/lanes/i1/ui/node_modules/x.js": "lanes",
		"/w/_work/issues/lanes":                         "lanes",
		"/w/_work/issues/lanesX/f":                      "work",
		"/System/Volumes/Data/w/_work/tasks/t.md":       "work",
		filepath.Join(targetResolved, "f"):              "linked",
		"/c/a/x.jsonl":                                  "transcripts",
		"/c/b/y.jsonl":                                  "transcripts",
		"/w/_workshop/f":                                "rest",
	} {
		one := NewTally(trees)
		one.Add(path, 0)

		c := one.Counts()
		if got := treeName(&c); got != want {
			t.Errorf("%s in %s, want %s", path, got, want)
		}

		tally.Add(path, 0)
	}

	c := tally.Counts()
	if c.Total != 8 || c.Rest != 1 {
		t.Errorf("total %d, rest %d, want 8 and 1", c.Total, c.Rest)
	}

	wantTrees := []Count{{"work", 2}, {"lanes", 2}, {"linked", 1}, {"transcripts", 2}, {"empty", 0}}
	if !slices.Equal(c.Trees, wantTrees) {
		t.Errorf("trees %v, want %v", c.Trees, wantTrees)
	}

	for i := range 12 {
		for range i + 1 {
			tally.Add(fmt.Sprintf("/r/d%02d/a/b/c/d/e/f", i), 0)
		}
	}

	dirs := tally.Counts().RestDirs
	if len(dirs) != restShown || dirs[0] != (Count{"/r/d11/a/b/c", 12}) || dirs[9] != (Count{"/r/d02/a/b/c", 3}) {
		t.Errorf("rest dirs %v, want 10 cut to 5 components, busiest first", dirs)
	}
}

// treeName is the one tree with an event in c, else rest.
func treeName(c *Counts) string {
	for _, tr := range c.Trees {
		if tr.Events > 0 {
			return tr.Name
		}
	}

	return "rest"
}

func TestTallyDropped(t *testing.T) {
	t.Parallel()

	tally := NewTally(nil)
	tally.Add("/a/b", FlagMustScanSubDirs)
	tally.Add("/a/b", FlagUserDropped|FlagMustScanSubDirs)
	tally.Add("/a/b", FlagKernelDropped)
	tally.Add("/a/b", 0x10)

	c := tally.Counts()
	if c.Total != 4 || c.MustScanSubDirs != 2 || c.UserDropped != 1 || c.KernelDropped != 1 {
		t.Errorf("counts %+v, want total 4, must scan 2, user 1, kernel 1", c)
	}
}
