package repocfg

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func loadEntries(t *testing.T, doc string) (Entries, error) {
	t.Helper()

	file := filepath.Join(t.TempDir(), EntriesFile)
	if err := os.WriteFile(file, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}

	return LoadEntries(file)
}

func TestParseEntriesUnknownField(t *testing.T) {
	t.Parallel()

	_, err := ParseEntries([]byte("grp/a:\n  worktree:\n    copy: [.env]\n"))
	if !errors.Is(err, ErrConfig) || !strings.Contains(err.Error(), "worktree") {
		t.Errorf("err = %v, want ErrConfig naming worktree", err)
	}
}

func TestParseEntriesEmpty(t *testing.T) {
	t.Parallel()

	if e, err := ParseEntries(nil); err != nil || len(e) != 0 {
		t.Errorf("empty = %v, %v", e, err)
	}
}

func TestLoadEntriesNone(t *testing.T) {
	t.Parallel()

	e, err := LoadEntries(filepath.Join(t.TempDir(), "none.yaml"))
	if err != nil || len(e) != 0 {
		t.Errorf("missing file = %v, %v", e, err)
	}

	if e, err = loadEntries(t, ""); err != nil || len(e) != 0 {
		t.Errorf("empty file = %v, %v", e, err)
	}
}

func TestLoadEntriesCIOptional(t *testing.T) {
	t.Parallel()

	e, err := loadEntries(t, "grp/a:\n  ci_optional: true\ngrp/b: {}\n")
	if err != nil {
		t.Fatal(err)
	}

	if a, _ := e.Of("grp/a"); !a.CIOptional {
		t.Error("ci_optional: true did not decode")
	}

	if b, _ := e.Of("grp/b"); b.CIOptional {
		t.Error("an entry without ci_optional is optional")
	}

	if _, err = loadEntries(t, "grp/a:\n  ci_optionl: true\n"); !errors.Is(err, ErrConfig) {
		t.Errorf("unknown key = %v, want ErrConfig", err)
	}
}

func TestLoadEntriesNoReview(t *testing.T) {
	t.Parallel()

	e, err := loadEntries(t, "grp/a:\n  no_review: true\ngrp/b: {}\n")
	if err != nil {
		t.Fatal(err)
	}

	if a, _ := e.Of("grp/a"); !a.NoReview {
		t.Error("no_review: true did not decode")
	}

	if b, _ := e.Of("grp/b"); b.NoReview {
		t.Error("an entry without no_review is no_review")
	}
}

func TestLoadEntries(t *testing.T) {
	t.Parallel()

	e, err := loadEntries(t, `
grp/svc:
  description: the service
  kind: work
  tags: [backend]
  depends: [grp/lib, grp/gone]
  limits: [no push rights]
  notes: text
  checks: [lint]
grp/lib:
grp/empty: {}
`)
	if err != nil {
		t.Fatal(err)
	}

	for _, key := range []string{"grp/svc", "grp/lib", "grp/empty"} {
		if _, ok := e.Of(key + "/"); !ok {
			t.Errorf("%s is not registered", key)
		}
	}

	svc, _ := e.Of("grp/svc")
	if svc.Kind != KindWork || svc.Description != "the service" || !slices.Equal(svc.Limits, []string{"no push rights"}) {
		t.Errorf("entry %+v", svc)
	}

	if !slices.Equal(svc.Checks, []string{"lint"}) {
		t.Errorf("checks %v", svc.Checks)
	}

	if got := e.Problems(); len(got) != 1 || got[0] != "grp/svc depends on grp/gone, which has no entry" {
		t.Errorf("problems %v", got)
	}
}

func TestLoadEntriesRefuses(t *testing.T) {
	t.Parallel()

	for name, doc := range map[string]string{
		"outside key": "../x: {}\n",
		"bad kind":    "grp/x: {kind: hobby}\n",
		"unknown key": "grp/x: {colour: red}\n",
		"bad check":   "grp/x: {checks: [\"make lint\"]}\n",
		"other colon": "grp/x: {checks: [\"patrol:yaml\"]}\n",
		"bare run":    "grp/x: {checks: [\"run:\"]}\n",
		"blank run":   "grp/x: {checks: [\"run:   \"]}\n",
	} {
		_, err := loadEntries(t, doc)
		if !errors.Is(err, ErrConfig) {
			t.Errorf("%s: %v, want ErrConfig", name, err)

			continue
		}

		for _, form := range []string{"run:COMMAND", CheckNone, CheckJSON} {
			if !strings.Contains(err.Error(), form) && strings.Contains(name, "check") {
				t.Errorf("%s: %v does not name %s", name, err, form)
			}
		}
	}
}

func TestLoadEntriesTakesTheJSONCheck(t *testing.T) {
	t.Parallel()

	e, err := loadEntries(t, "grp/x: {checks: [lint, \"patrol:json\", \"run:yamllint .\", \"patrol:none\"]}\n")
	if err != nil {
		t.Fatal(err)
	}

	if x, _ := e.Of("grp/x/"); !slices.Equal(x.Checks, []string{"lint", CheckJSON, "run:yamllint .", CheckNone}) {
		t.Errorf("checks %v", x.Checks)
	}
}

func TestRunCommand(t *testing.T) {
	t.Parallel()

	for in, want := range map[string][]string{"run:a  b": {"a", "b"}, "run:": nil, "run: ": nil, "lint": nil} {
		if got, ok := RunCommand(in); !slices.Equal(got, want) || ok != (want != nil) {
			t.Errorf("RunCommand(%q) = %v, %v, want %v", in, got, ok, want)
		}
	}
}

func TestEntriesMerged(t *testing.T) {
	t.Parallel()

	e := Entries{"grp/svc": {Description: "d"}, "grp/lib": {}}
	c := Config{"grp/svc": {Make: Make{Targets: []string{"check"}}}}

	m := e.Merged("grp/svc", c)
	if m.Description != "d" || m.Settings == nil || !slices.Equal(m.Settings.Make.Targets, []string{"check"}) {
		t.Errorf("merged %+v", m)
	}

	if m = e.Merged("grp/lib", c); m.Settings != nil {
		t.Errorf("settings of a repo without any = %+v", m.Settings)
	}
}

func TestSetChecks(t *testing.T) {
	t.Parallel()

	const doc = "# head\ngrp/a:\n  description: A # keep\n  checks:\n    - old\n    - older\n  kind: work\n\n" +
		"grp/b:\n  kind: work\n  checks: [old]\n\n# tail\ngrp/c:\n\ngrp/d:\n  notes: d\n"

	want := []string{"lint", "run:go vet ./...", CheckJSON}

	out, err := SetChecks([]byte(doc), "grp/b", want)
	if err != nil {
		t.Fatal(err)
	}

	wantDoc := strings.Replace(doc, "  checks: [old]\n", "  checks:\n    - lint\n    - run:go vet ./...\n    - patrol:json\n", 1)
	if string(out) != wantDoc {
		t.Errorf("out =\n%s\nwant\n%s", out, wantDoc)
	}

	for repo, tail := range map[string]string{"grp/c": "grp/c:\n  checks:\n    - lint\n\ngrp/d:", "grp/d": "  notes: d\n  checks:\n    - lint\n",
		"grp/a": "  checks:\n    - lint\n  kind: work\n\ngrp/b:"} {
		o, serr := SetChecks([]byte(doc), repo, []string{"lint"})
		if serr != nil || !strings.Contains(string(o), tail) || strings.Count(string(o), "\n") < strings.Count(doc, "\n")-2 {
			t.Errorf("%s: %q, %v", repo, o, serr)
		}
	}

	e, err := ParseEntries(out)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(e["grp/b"].Checks, want) {
		t.Errorf("checks = %v", e["grp/b"].Checks)
	}

	if e["grp/b"].Kind != KindWork || !slices.Equal(e["grp/a"].Checks, []string{"old", "older"}) || e["grp/a"].Description != "A" {
		t.Errorf("other fields changed: %+v", e)
	}

	for _, s := range []string{"# head", "# keep", "# tail", "grp/c:"} {
		if !strings.Contains(string(out), s) {
			t.Errorf("lost %q in\n%s", s, out)
		}
	}

	for name, c := range map[string]struct {
		repo   string
		checks []string
	}{
		"unknown": {"grp/x", []string{"lint"}},
		"empty":   {"grp/a", nil},
		"bad":     {"grp/a", []string{"make lint"}},
	} {
		if out, err := SetChecks([]byte(doc), c.repo, c.checks); err == nil || out != nil {
			t.Errorf("%s: out %q, err %v", name, out, err)
		}
	}
}
