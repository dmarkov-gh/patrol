package localfeatures_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"go.yaml.in/yaml/v3"

	"patrol/internal/localfeatures"
)

func TestCheckRowsRefuses(t *testing.T) {
	t.Parallel()

	builtin := []string{"tasks", "jira"}

	good := localfeatures.Row{Enable: true, Name: "dotfiles"}
	if err := localfeatures.CheckRows([]localfeatures.Row{good, {Name: "abs", Path: "/x/src"}, {Name: "home", Path: "~/x/src"}}, builtin); err != nil {
		t.Fatalf("good rows: %v", err)
	}

	for why, rows := range map[string][]localfeatures.Row{
		"a relative path":          {{Name: "x", Path: "elsewhere/x"}},
		"another user's home":      {{Name: "x", Path: "~user/x"}},
		"a .. under home":          {{Name: "x", Path: "~/../x"}},
		"a .. in an absolute path": {{Name: "x", Path: "/a/../x"}},
		"a bad name":               {{Name: "Bad_Name"}},
		"a path as a name":         {{Name: "../x"}},
		"a built-in name":          {{Name: "tasks"}},
		"a duplicate":              {good, {Name: "dotfiles", Path: "/x"}},
		"no name":                  {{}},
	} {
		if err := localfeatures.CheckRows(rows, builtin); !errors.Is(err, localfeatures.ErrRow) {
			t.Errorf("%s: got %v, want ErrRow", why, err)
		}
	}
}

func TestReadRows(t *testing.T) {
	t.Setenv("HOME", "/home/u")

	file := filepath.Join(t.TempDir(), "config.yml")

	if rows, err := localfeatures.ReadRows(file, nil); err != nil || len(rows) != 0 {
		t.Errorf("a missing file: %v, %v", rows, err)
	}

	put := func(text string) {
		t.Helper()

		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	put("out: {enable: true, path: ~/src/any/, dir: ~/x, what: w, allow: []}\nin: {enable: false, path: }\n" +
		"../up: {enable: true}\nnum: {enable: true, path: 5}\ntasks: {enable: true}\napp: {log: {}}\n")

	rows, err := localfeatures.ReadRows(file, []string{"tasks"})

	want := []localfeatures.Row{{Name: "in"}, {Enable: true, Name: "out", Path: "~/src/any/", Options: map[string]any{"dir": "~/x"}}}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows %+v, %v; want %+v", rows, err, want)
	}

	if in, out := rows[0].Source("/p"), rows[1].Source("/p"); in != "/p/local/features/in" || out != "/home/u/src/any" {
		t.Errorf("sources %s and %s", in, out)
	}

	put("out: [unclosed\n")

	if _, err = localfeatures.ReadRows(file, nil); err == nil {
		t.Error("a config that does not parse gave no error")
	}
}

func TestRegisterTwicePanics(t *testing.T) {
	t.Parallel()

	first := func(*yaml.Node, localfeatures.Host) (*localfeatures.Feature, error) { return nil, nil } //nolint:nilnil // a stub
	localfeatures.Register("registertwice", first)

	defer func() {
		if recover() == nil {
			t.Error("a second Register of one name did not panic")
		}

		if _, ok := localfeatures.Registered()["registertwice"]; !ok {
			t.Error("Registered lacks the first")
		}
	}()

	localfeatures.Register("registertwice", first)
}
