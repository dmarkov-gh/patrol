package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDocAnchorsParse(t *testing.T) {
	t.Parallel()

	doc := strings.Join([]string{
		"The `Pay.Create` call <!-- a/b.go:3 --> and `<name> picture_method` <!-- a/b.go:5-9 --><!-- c.go:1 -->",
		"<!-- a/b.go:7 -->",
		"Plain <!-- TODO: x --> and `Foo` <!-- <path>:1 --> and `ok`",
		"`a->BarBaz` `x::Quux.Last` `ab`",
	}, "\n")

	want := []docAnchor{
		{DocLine: 1, Path: "a/b.go", From: 3, To: 3, Names: []string{"Create", "picture_method"}},
		{DocLine: 1, Path: "a/b.go", From: 5, To: 9, Names: []string{"Create", "picture_method"}},
		{DocLine: 1, Path: "c.go", From: 1, To: 1, Names: []string{"Create", "picture_method"}},
		{DocLine: 2, Path: "a/b.go", From: 7, To: 7},
	}

	got := docAnchors(doc)
	if len(got) != len(want) {
		t.Fatalf("anchors %+v, want %+v", got, want)
	}

	for k := range want {
		if got[k].DocLine != want[k].DocLine || got[k].Path != want[k].Path || got[k].From != want[k].From ||
			got[k].To != want[k].To || !slices.Equal(got[k].Names, want[k].Names) {
			t.Errorf("anchor %d is %+v, want %+v", k, got[k], want[k])
		}
	}

	if names := anchorNames("`a->BarBaz` `x::Quux.Last` `ab` `func (<T>) Name()`"); !slices.Equal(names, []string{"BarBaz", "Last", "func", "Name"}) {
		t.Errorf("names %q", names)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func anchorTree(t *testing.T) (wt, outside string) {
	t.Helper()

	dir := t.TempDir()
	wt, outside = filepath.Join(dir, "wt"), filepath.Join(dir, "secret.go")

	writeFile(t, filepath.Join(wt, "code.go"), "package x\n\nfunc PictureMethod() {}\nfunc other() {}\n")
	writeFile(t, outside, "func PictureMethod() {}\n")

	if err := os.Symlink(outside, filepath.Join(wt, "link.go")); err != nil {
		t.Fatal(err)
	}

	return wt, outside
}

func TestAnchorBlockFaults(t *testing.T) {
	t.Parallel()

	wt, outside := anchorTree(t)

	writeFile(t, filepath.Join(wt, "docs", "a.md"), strings.Join([]string{
		"`x` <!-- gone.go:1 -->",
		"`x` <!-- ../secret.go:1 -->",
		"`x` <!-- " + outside + ":1 -->",
		"`x` <!-- link.go:1 -->",
		"`x` <!-- code.go:99 -->",
		"`x` <!-- code.go:4-2 -->",
		"`x` <!-- code.go:0 -->",
		"`picture_method` <!-- code.go:3 -->",
		"`pictureMethod` <!-- code.go:3 -->",
		"`nothing_here` <!-- code.go:4 -->",
		"<!-- code.go:3 -->",
	}, "\n"))

	got := anchorBlock(wt, []string{"docs/a.md", "docs/deleted.md"})

	for _, want := range []string{"11 anchors, 7 faults, 1 name misses", "1 unnamed",
		"fault docs/a.md:1 `gone.go:1`: no such file", "fault docs/a.md:2 `../secret.go:1`: no such file",
		"fault docs/a.md:3 `" + outside + ":1`: no such file", "fault docs/a.md:4 `link.go:1`: no such file",
		"`code.go:99`: the file has 4 lines", "fault docs/a.md:6 `code.go:4-2`: not a line range",
		"fault docs/a.md:7 `code.go:0`: not a line range",
		"miss docs/a.md:10 `code.go:4`: none of `nothing_here`; first line: func other() {}",
		"unnamed docs/a.md:11 `code.go:3`: func PictureMethod() {}"} {
		if !strings.Contains(got, want) {
			t.Errorf("anchor block lacks %q:\n%s", want, got)
		}
	}

	if strings.Contains(got, "docs/a.md:8") || strings.Contains(got, "docs/a.md:9") {
		t.Errorf("a name match listed: %s", got)
	}

	if strings.Index(got, "- fault") > strings.Index(got, "- miss") || strings.Index(got, "- miss") > strings.Index(got, "- unnamed") {
		t.Errorf("faults, then misses, then unnamed expected: %s", got)
	}
}

func TestAnchorBlockCapAndEmpty(t *testing.T) {
	t.Parallel()

	wt, _ := anchorTree(t)

	var doc strings.Builder

	for k := range 200 {
		fmt.Fprintf(&doc, "`x` <!-- missing%d.go:1 -->\n", k)
	}

	doc.WriteString("`x` <!-- code.go:99 -->\n")

	writeFile(t, filepath.Join(wt, "big.md"), doc.String())
	writeFile(t, filepath.Join(wt, "plain.md"), "no anchors <!-- note --> here\n")

	got := anchorBlock(wt, []string{"big.md"})
	if len(got) > anchorCap+200 || !strings.Contains(got, "more entries cut") || !strings.Contains(got, "201 anchors, 201 faults") {
		t.Errorf("capped block %d bytes: %.300s", len(got), got)
	}

	if got := anchorBlock(wt, []string{"plain.md", "deleted.md"}); got != "" {
		t.Errorf("block %q, want none", got)
	}
}
