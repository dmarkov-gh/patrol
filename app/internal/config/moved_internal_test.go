package config

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestMigrate(t *testing.T) {
	t.Parallel()

	moved := map[string]string{"a.old": "b.c.new", "x.gone": "x.here"}
	in := "a:\n  old: 1 # keep\n  stay: 2\nx:\n  gone: 3\n"

	out, done, err := Migrate([]byte(in), moved)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(done, []string{"a.old", "x.gone"}) {
		t.Errorf("done %v", done)
	}

	want := "a:\n  stay: 2\nx:\n  here: 3\nb:\n  c:\n    new: 1 # keep\n"
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}

	if again, done, err := Migrate(out, moved); err != nil || len(done) != 0 || string(again) != want {
		t.Errorf("second pass: %q %v %v", again, done, err)
	}
}

func TestMigrateTaken(t *testing.T) {
	t.Parallel()

	if _, _, err := Migrate([]byte("a: {old: 1, new: 2}\n"), map[string]string{"a.old": "a.new"}); !errors.Is(err, ErrMoved) {
		t.Errorf("%v", err)
	}
}

func TestCheckMoved(t *testing.T) {
	t.Parallel()

	moved := map[string]string{"a.old": "a.new"}

	err := CheckMoved(&YAML{Data: []byte("a: {old: 1}\n")}, moved)
	if !errors.Is(err, ErrMoved) || !strings.Contains(err.Error(), "a.new") || !strings.Contains(err.Error(), "config migrate") {
		t.Errorf("%v", err)
	}

	if err = CheckMoved(&YAML{Data: []byte("a: {new: 1}\n")}, moved); err != nil {
		t.Errorf("%v", err)
	}

	if err = CheckMoved(&YAML{}, moved); err != nil {
		t.Errorf("empty: %v", err)
	}
}
