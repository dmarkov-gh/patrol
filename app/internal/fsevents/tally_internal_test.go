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

func TestTallySplit(t *testing.T) {
	t.Parallel()

	tally := NewTally([]Tree{
		{Name: "tmp", Dirs: []string{"/t"}, Split: true},
		{Name: "cache", Dirs: []string{"/t/cache"}},
	})

	for _, p := range []string{
		"/t/TestX123/001/a", "/t/TestX9", "/System/Volumes/Data/t/TestX4/b", "/t/go-build456/c", "/t/789/d",
		"/t", "/t/cache/e", "/u/TestX1/f",
	} {
		tally.Add(p, 0)
	}

	want := []Count{{"Test*", 3}, {"TestX", 3}, {"789", 1}, {"go-build", 1}}
	if got := tally.Counts().SplitDirs; !slices.Equal(got, want) {
		t.Errorf("split dirs %v, want %v", got, want)
	}

	for i := range restShown {
		tally.Add(fmt.Sprintf("/t/busy-%c/f", 'a'+i), 0)
		tally.Add(fmt.Sprintf("/t/busy-%c/g", 'a'+i), 0)
	}

	tally.Add("/t/TestY1/f", 0)

	got := tally.Counts().SplitDirs
	if len(got) != restShown+1 || got[0] != (Count{"Test*", 4}) || slices.Contains(got, Count{"TestY", 1}) {
		t.Errorf("split dirs %v, want Test* summing TestY, outside the %d busiest", got, restShown)
	}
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
