package config

import (
	"errors"
	"testing"
)

type section struct {
	Name  string `yaml:"name"`
	calls []string
	bad   error
}

func (s *section) Initialize() error {
	s.calls = append(s.calls, "initialize")

	return nil
}

func (s *section) Validate() error {
	s.calls = append(s.calls, "validate")

	return s.bad
}

const doc = "app:\n  one:\n    name: first\n  list: [1]\n  scalar: x\n"

var errBad = errors.New("bad")

func TestParse(t *testing.T) {
	t.Parallel()

	var s section

	if err := (&YAML{Data: []byte(doc)}).Parse(&s, "app:one"); err != nil || s.Name != "first" {
		t.Fatalf("got %+v, %v", s, err)
	}

	if err := (&YAML{Data: []byte(doc)}).Parse(&s, "app:two"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing section: %v", err)
	}

	if err := (&YAML{Data: []byte(doc)}).Parse(&s, "app:scalar:deeper"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("key under a scalar: %v", err)
	}

	if err := (&YAML{Data: []byte(doc)}).Parse(&s, "app:scalar"); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("scalar section: %v", err)
	}

	if err := (&YAML{Data: []byte("app: [")}).Parse(&s, "app"); err == nil {
		t.Error("broken yaml parsed")
	}
}

func TestParseStrict(t *testing.T) {
	t.Parallel()

	data := []byte("app:\n  one:\n    name: first\n    extra: 1\n")

	if err := (&YAML{Data: data}).Parse(new(section), "app:one"); err != nil {
		t.Errorf("lenient: %v", err)
	}

	if err := (&YAML{Data: data, Strict: true}).Parse(new(section), "app:one"); err == nil {
		t.Error("strict accepted an unknown key")
	}
}

func TestRead(t *testing.T) {
	t.Parallel()

	p := &YAML{Data: []byte(doc)}

	s, err := read(p, "app:one", new(section), false)
	if err != nil || s.Name != "first" || len(s.calls) != 2 || s.calls[0] != "initialize" || s.calls[1] != "validate" {
		t.Fatalf("got %+v, %v", s, err)
	}

	if _, err = read(p, "app:two", new(section), false); !errors.Is(err, ErrNotFound) {
		t.Errorf("required missing section: %v", err)
	}

	if _, err = read(p, "app:one", &section{bad: errBad}, false); !errors.Is(err, errBad) {
		t.Errorf("validate error: %v", err)
	}

	if _, err = read(nil, "app:one", new(section), false); !errors.Is(err, ErrNoParser) {
		t.Errorf("nil parser: %v", err)
	}
}

func TestReadOptional(t *testing.T) {
	t.Parallel()

	p := &YAML{Data: []byte(doc)}

	s, err := ReadOptional(p, "app:two", new(section))
	if err != nil || s.Name != "" || len(s.calls) != 2 {
		t.Fatalf("missing optional section: %+v, %v", s, err)
	}

	if _, err = ReadOptional(p, "app:two", &section{bad: errBad}); !errors.Is(err, errBad) {
		t.Errorf("a missing optional section skipped Validate: %v", err)
	}

	if _, err = ReadOptional(p, "app:scalar", new(section)); err == nil {
		t.Error("a scalar optional section passed")
	}
}

func TestNullSectionIsAbsent(t *testing.T) {
	t.Parallel()

	y := &YAML{Data: []byte("app:\nissues: {}\n"), Strict: true}

	if err := y.Parse(&struct{}{}, "app"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a null section: %v, want it absent", err)
	}

	if err := y.Parse(&struct{}{}, "issues"); err != nil {
		t.Errorf("an empty section: %v", err)
	}
}
