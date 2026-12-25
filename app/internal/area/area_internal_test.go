package area

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"patrol/internal/agents"
	"patrol/internal/features"
	"patrol/internal/repotest"
)

func TestBuiltinAreaPathsExist(t *testing.T) {
	t.Parallel()

	areas := Builtin()
	for i := range areas {
		for _, p := range areas[i].Paths {
			if _, err := os.Stat(repotest.Path(p)); err != nil {
				t.Errorf("%s: %v", areas[i].Agent, err)
			}
		}
	}
}

func good() Area {
	return Area{Agent: "guard", Name: "Nickname", Title: "Security", Critter: Critter{Kind: "duty"}, Scope: ScopePatrol, Paths: []string{"app/"},
		Jobs: []AgentJob{{Feature: "security", Name: "vuln", Every: time.Hour, Timeout: time.Minute}}}
}

func TestCheck(t *testing.T) {
	t.Parallel()

	if err := (Areas{good()}).Check(); err != nil {
		t.Fatal(err)
	}

	for name, edit := range map[string]func(*Area){
		"agent":       func(a *Area) { a.Agent = "Guard" },
		"title":       func(a *Area) { a.Title = "" },
		"critter":     func(a *Area) { a.Critter.Kind = "" },
		"scope":       func(a *Area) { a.Scope = "everything" },
		"interval":    func(a *Area) { a.Deep = -time.Hour },
		"path":        func(a *Area) { a.Paths = []string{"../x"} },
		"unclean":     func(a *Area) { a.Paths = []string{"app//x/"} },
		"job name":    func(a *Area) { a.Jobs[0].Name = "Vuln Check" },
		"job every":   func(a *Area) { a.Jobs[0].Every = 0 },
		"job timeout": func(a *Area) { a.Jobs[0].Timeout = 0 },
		"job deep":    func(a *Area) { a.Jobs[0].Name = DeepJob },
	} {
		a := good()
		edit(&a)

		if err := (Areas{a}).Check(); !errors.Is(err, ErrAreas) {
			t.Errorf("%s passed: %v", name, err)
		}
	}

	if err := (Areas{good(), good()}).Check(); !errors.Is(err, ErrAreas) {
		t.Errorf("a twice: %v", err)
	}
}

func write(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

func TestCheckFilesMatchesJobsToScripts(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	a := good()

	if err := (Areas{a}).CheckFiles(root); !errors.Is(err, ErrAreas) {
		t.Fatalf("no agent file passed: %v", err)
	}

	write(t, filepath.Join(root, ".claude", "agents", "guard.md"), "x", 0o644)
	write(t, filepath.Join(root, "app", "go.mod"), "x", 0o644)
	write(t, filepath.Join(root, Dir("security"), "README"), "x", 0o644)

	if err := (Areas{a}).CheckFiles(root); !errors.Is(err, ErrAreas) {
		t.Fatalf("a job without an executable passed: %v", err)
	}

	write(t, filepath.Join(root, Dir("security"), "vuln"), "#!/bin/sh\n", 0o755)

	if err := (Areas{a}).CheckFiles(root); err != nil {
		t.Fatal(err)
	}

	write(t, filepath.Join(root, Dir("security"), "extra"), "#!/bin/sh\n", 0o755)

	if err := (Areas{a}).CheckFiles(root); !errors.Is(err, ErrAreas) {
		t.Fatalf("an executable without a job passed: %v", err)
	}

	a.Jobs = nil
	if err := (Areas{a}).CheckFiles(root); !errors.Is(err, ErrAreas) {
		t.Fatalf("executables with no jobs passed: %v", err)
	}
}

func TestBuiltinChecks(t *testing.T) {
	t.Parallel()

	if err := Builtin().Check(); err != nil {
		t.Fatal(err)
	}
}

func TestJobIDsAndEvery(t *testing.T) {
	t.Parallel()

	a := good()
	a.Jobs = append(a.Jobs, AgentJob{Feature: "security", Name: "audit", Every: time.Minute, Timeout: time.Minute})

	if ids := a.JobIDs(); len(ids) != 2 || ids[0] != "security/vuln" || ids[1] != "security/audit" {
		t.Fatalf("job ids %v", ids)
	}

	if got := a.Every(); got != time.Minute {
		t.Fatalf("every %s, want the shortest", got)
	}

	if got := (&Area{}).Every(); got != 0 {
		t.Fatalf("an area without jobs runs every %s", got)
	}
}

func TestJobOverrides(t *testing.T) {
	t.Parallel()

	two := 2 * time.Hour
	zero := time.Duration(0)
	hour := time.Hour

	base := Areas{good()}

	out, err := base.With(map[string]agents.Settings{"guard": {Jobs: map[string]agents.JobOverride{"vuln": {Every: &two, Timeout: &hour}}}})
	if err != nil {
		t.Fatal(err)
	}

	if j := out[0].Jobs[0]; j.Every != two || j.Timeout != hour {
		t.Fatalf("override %+v", j)
	}

	if j := base[0].Jobs[0]; j.Every != time.Hour || j.Timeout != time.Minute {
		t.Fatalf("the override changed the built-in jobs: %+v", j)
	}

	for name, o := range map[string]map[string]agents.Settings{
		"unknown job":  {"guard": {Jobs: map[string]agents.JobOverride{"ghost": {Every: &two}}}},
		"zero every":   {"guard": {Jobs: map[string]agents.JobOverride{"vuln": {Every: &zero}}}},
		"zero timeout": {"guard": {Jobs: map[string]agents.JobOverride{"vuln": {Timeout: &zero}}}},
		"unknown area": {"ghost": {Jobs: map[string]agents.JobOverride{"vuln": {Every: &two}}}},
	} {
		if _, err = base.With(o); !errors.Is(err, ErrAreas) {
			t.Errorf("%s passed: %v", name, err)
		}
	}
}

func TestDeepJobNamesAgree(t *testing.T) {
	t.Parallel()

	if DeepJob != features.DeepJob {
		t.Errorf("area.DeepJob %q, features.DeepJob %q", DeepJob, features.DeepJob)
	}
}
