package cli

import (
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"patrol/internal/gate"
	"patrol/internal/tracker"
)

func TestMakeKeepsAPass(t *testing.T) {
	t.Parallel()

	coder := caller{session: tracker.StepSession(7, tracker.RoleCoder, 9)}
	long := map[string]time.Duration{"slow": time.Hour}

	for _, c := range []struct {
		name, target string
		who          caller
		vars         []string
		fresh, want  bool
	}{
		{name: "plain coder run", target: "t", who: coder, want: true},
		{name: "vars", target: "t", who: coder, vars: []string{"FILTER=a"}},
		{name: "fresh volumes", target: "t", who: coder, fresh: true},
		{name: "reviewer", target: "t", who: caller{session: tracker.StepSession(7, tracker.RoleReviewer, 9)}},
		{name: "no step", target: "t"},
		{name: "long target", target: "slow", who: coder},
	} {
		step, ok := passStep(long, c.target, t.TempDir(), c.who, c.vars, c.fresh)
		if ok != c.want || ok && step != 9 {
			t.Errorf("%s: step %d, %t", c.name, step, ok)
		}
	}

	if runtime.GOOS != "darwin" {
		t.Skip("the copy is an APFS clone")
	}

	a := stewardApp(t, "")
	ctx := t.Context()

	if _, err := a.DB.ExecContext(ctx, `INSERT INTO task (key, stage) VALUES ('A-1', 'parts')`); err != nil {
		t.Fatal(err)
	}

	ids, err := a.Tracker.FileParts(ctx, "A-1", "planner", []tracker.PartSpec{{Name: "api", Repo: "grp/svc", Branch: "A-1-api",
		Title: "Part api", Items: []string{"add the api file"}, DoneWhen: []string{"api exists"}, Size: tracker.SizeS}})
	if err != nil {
		t.Fatal(err)
	}

	res, err := a.DB.ExecContext(ctx, `INSERT INTO item_step (item, attempt, step, round, role, model, effort, started, ended,
		result, output) VALUES (?, 1, 'code', 1, 'coder', '', '', 1, 2, 'done', '{}')`, ids[0])
	if err != nil {
		t.Fatal(err)
	}

	step, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}

	w := gitRepoWith(t, "a", "one\n")
	putFile(t, filepath.Join(w, "Makefile"), "ok:\n\t@true\nfail:\n\t@false\nrewrite:\n\t@echo two > a\n"+
		"outside:\n\t@echo x > "+filepath.Join(w, "new")+"\nunadded:\n\t@echo two > fresh\n")
	putFile(t, filepath.Join(w, "fresh"), "one\n")

	dir, steps := filepath.Join(t.TempDir(), "shared", "make"), t.TempDir()

	for _, c := range []struct {
		target string
		kept   bool
	}{{"ok", true}, {"fail", false}, {"rewrite", false}, {"outside", false}, {"unadded", false}} {
		if err := a.Tracker.KeepMakePass(ctx, step, c.target, "earlier", "earlier.log"); err != nil {
			t.Fatal(err)
		}

		waits := makeWaits{gate: gate.DefaultConfig()}
		run := keepingPass(ctx, a.Tracker, step, c.target, w, &waits, func(vars []string) error {
			return makeInCopy(ctx, caller{}, w, w, c.target, vars, nil, dir, time.Hour, nil, nil, false, nil, nil, nil, steps, nil,
				waits, false)
		})

		if err := run(nil); (err != nil) != (c.target == "fail") {
			t.Fatalf("%s: %v", c.target, err)
		}

		pass, ok, err := a.Tracker.MakePass(ctx, ids[0], c.target)
		if err != nil {
			t.Fatal(err)
		}

		if ok != c.kept || ok && (pass.Tree == "earlier" || filepath.Dir(pass.Log) != steps) {
			t.Errorf("%s: pass %+v, %t", c.target, pass, ok)
		}
	}
}
