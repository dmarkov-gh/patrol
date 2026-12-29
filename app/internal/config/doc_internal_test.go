package config

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"
)

type (
	docLevel int

	docLeaf struct{ A, B string }

	docEntry struct {
		Name string `yaml:"name" doc:"the entry name"`
		Port int    `yaml:"port" doc:"the entry port"`
	}

	DocInner struct {
		Size int `yaml:"size" doc:"the size"`
	}

	docSection struct {
		DocInner `yaml:",inline"`

		Level   docLevel            `yaml:"level"`
		Skipped string              `yaml:"-"`
		Wait    time.Duration       `yaml:"wait"  doc:"how long it waits"`
		Tags    []string            `yaml:"tags"  doc:"its tags"`
		Pin     *DocInner           `yaml:"pin"   doc:"the pinned inner"`
		Rows    map[string]docEntry `yaml:"rows"  doc:"rows by name"`
		List    []docEntry          `yaml:"list"  doc:"rows in order"`
		Extra   map[string][]string `yaml:"extra" doc:"lists by name"`
		Plain   docLeaf
	}
)

func (docLevel) MarshalText() ([]byte, error) { return nil, nil }

func keyNames(keys []Key) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k.Name
	}

	return out
}

func TestKeys(t *testing.T) {
	t.Parallel()

	keys := Keys(reflect.TypeFor[docSection]())

	want := []string{"size", "level", "wait", "tags", "pin", "rows", "list", "extra", "plain"}
	if !slices.Equal(keyNames(keys), want) {
		t.Fatalf("keys %v, want %v", keyNames(keys), want)
	}

	by := func(name string) Key { return keys[slices.Index(keyNames(keys), name)] }

	if k := by("pin"); !slices.Equal(keyNames(k.Keys), []string{"size"}) || k.Entry {
		t.Errorf("a pointer to a struct holds its keys: %+v", k)
	}

	if k := by("size"); k.Doc != "the size" {
		t.Errorf("an inline key keeps its doc: %+v", k)
	}

	for _, leaf := range []string{"level", "wait", "tags", "extra"} {
		if k := by(leaf); k.Entry || len(k.Keys) > 0 {
			t.Errorf("%s is a leaf: %+v", leaf, k)
		}
	}

	rows, list := by("rows"), by("list")
	checkEntries(t, &rows, &list)
}

func checkEntries(t *testing.T, rows, list *Key) {
	t.Helper()

	if !rows.Entry || rows.List || !slices.Equal(keyNames(rows.Keys), []string{"name", "port"}) {
		t.Errorf("a map of structs is an entry: %+v", rows)
	}

	if !list.Entry || !list.List {
		t.Errorf("a list of structs is a list entry: %+v", list)
	}

	if got := Shape(rows); got != "NAME: {name, port}" {
		t.Errorf("map shape %q", got)
	}

	if got := Shape(list); got != "- {name, port}" {
		t.Errorf("list shape %q", got)
	}
}

type (
	docBound struct {
		Bound docLeaf `yaml:"bound" doc:"the bound"`
	}

	docWrap struct {
		Rows map[string]docBound `yaml:"rows" doc:"rows"`
	}
)

// TestKeysLeafInEntry: a described struct whose fields have no doc is a leaf inside an entry only.
func TestKeysLeafInEntry(t *testing.T) {
	t.Parallel()

	if k := Keys(reflect.TypeFor[docBound]())[0]; len(k.Keys) == 0 {
		t.Errorf("a section-level struct keeps its keys: %+v", k)
	}

	if k := Keys(reflect.TypeFor[docWrap]())[0].Keys[0]; len(k.Keys) != 0 {
		t.Errorf("a struct in an entry is a leaf: %+v", k)
	}
}

func TestDoc(t *testing.T) {
	t.Parallel()

	root := Section{Name: "s", Type: reflect.TypeFor[docSection]()}.Key()

	for path, want := range map[string]string{
		"size":         "the size",
		"pin.size":     "the size",
		"rows.a.port":  "the entry port",
		"rows.a.name":  "the entry name",
		"list[2].port": "the entry port",
		"extra.k":      "lists by name",
		"tags":         "its tags",
		"rows.a":       "rows by name",
		"nope":         "",
	} {
		if got := Doc(&root, path); got != want {
			t.Errorf("Doc(%q) = %q, want %q", path, got, want)
		}
	}

	m := Section{Name: "m", Type: reflect.TypeFor[map[string]docEntry]()}.Key()
	if got := Doc(&m, "x.port"); got != "the entry port" {
		t.Errorf("a map section: %q", got)
	}

	l := Section{Name: "l", Type: reflect.TypeFor[[]docEntry]()}.Key()
	if got := Doc(&l, "[0].name"); got != "the entry name" {
		t.Errorf("a list section: %q", got)
	}
}

func TestCommented(t *testing.T) {
	t.Parallel()

	const in = "# head\n\na:\n  b: [1, 2] # line\n  # note\n  c:\n    - {x: 1}\nd: 1\n"

	got := string(Commented([]byte(in)))

	const want = "# head\n\n# a:\n#   b: [1, 2] # line\n  # note\n#   c:\n#     - {x: 1}\n# d: 1\n"
	if got != want {
		t.Errorf("commented %q, want %q", got, want)
	}

	y := &YAML{Data: []byte(got), Strict: true}

	if err := y.Parse(&struct{}{}, "a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a commented key is absent: %v", err)
	}
}
