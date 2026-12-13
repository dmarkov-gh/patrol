package gate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const laneCoder = "item:1:coder:1"

// laneReadEnv is laneEnv with files in the lane, a symlink out of it and a file whose name reads as an option.
func laneReadEnv(t *testing.T) (env Env, lane string) {
	t.Helper()

	env, lane = laneEnv(t)

	for _, f := range []string{
		"app/internal/runner/steps.go", "app/internal/runner/apply.go", "app/internal/engine/engine.go",
		"app/internal/engine/tick.go", "app/internal/store/db.go", "app/internal/store/.hidden.go", "ui/src/a.ts",
		"ui/src/b.ts", "app/links/a.go", "app/dash/a.go", "app/dash/-oout.go",
	} {
		p := filepath.Join(lane, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.MkdirAll(filepath.Join(env.Root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(env.Root, "s.go"), []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink(filepath.Join(env.Root, "s.go"), filepath.Join(lane, "app", "links", "secret.go")); err != nil {
		t.Fatal(err)
	}

	return env, lane
}

func TestLaneReadAllowed(t *testing.T) {
	t.Parallel()

	env, lane := laneReadEnv(t)

	for _, c := range [][2]string{
		{ // #39600
			"cd LANE/app; grep -n 'type Querier' -A6 internal/store/*.go; grep -rln 'CREATE TABLE item' internal/store | head -3",
			"( cd 'LANE/app' || exit; grep '-n' 'type Querier' '-A6' 'internal/store/db.go'; " +
				"grep '-rln' 'CREATE TABLE item' 'internal/store' | head '-3' )",
		},
		{ // #40925
			"cd LANE/app/internal/runner && grep -n \"func heldOK\" -A8 *.go; sed -n 485,500p steps.go; echo ---; sed -n 25,65p apply.go",
			"( cd 'LANE/app/internal/runner' || exit; grep '-n' 'func heldOK' '-A8' 'apply.go' 'steps.go'; " +
				"sed '-n' '485,500p' 'steps.go'; echo '---'; sed '-n' '25,65p' 'apply.go' )",
		},
		{ // #42615
			`cd LANE/app/internal && grep -rnE "rawDiff|\bItemDir\(" --exclude-dir=engine . | grep -v "^./runner/lane.go:20[5-9][0-9]" | cut -c1-160`,
			`( cd 'LANE/app/internal' || exit; grep '-rnE' 'rawDiff|\bItemDir\(' '--exclude-dir=engine' '.' | ` +
				`grep '-v' '^./runner/lane.go:20[5-9][0-9]' | cut '-c1-160' )`,
		},
		{ // #43931
			`cd LANE/app/internal/engine && grep -hoE "^func \(r \*Engine\) [A-Za-z]+" *.go | sort | tr '\n' ' '; echo; ` +
				`grep -n "func (r \*Runner) \(problem\|close\)(" LANE/app/internal/runner/*.go`,
			`( cd 'LANE/app/internal/engine' || exit; grep '-hoE' '^func \(r \*Engine\) [A-Za-z]+' 'engine.go' 'tick.go' | ` +
				`sort | tr '\n' ' '; echo; grep '-n' 'func (r \*Runner) \(problem\|close\)(' ` +
				`'LANE/app/internal/runner/apply.go' 'LANE/app/internal/runner/steps.go' )`,
		},
		{ // #42875
			`cd /dev/null 2>/dev/null; grep -rnE "\.clock\b|frozenNow" LANE/app/internal/runner | sed 's#.*/runner/##' | cut -c1-140`,
			`( grep '-rnE' '\.clock\b|frozenNow' 'LANE/app/internal/runner' | sed 's#.*/runner/##' | cut '-c1-140' )`,
		},
		{ // #44262
			`cd LANE/app/internal/runner 2>/dev/null; grep -n "cutShort\|cutByOutage(" LANE/app/internal/runner/steps.go | cut -c1-230`,
			`( cd 'LANE/app/internal/runner' || exit; grep '-n' 'cutShort\|cutByOutage(' 'LANE/app/internal/runner/steps.go' | ` +
				`cut '-c1-230' )`,
		},
		{ // #44611
			`cd LANE/ui && cat src/a.ts src/b.ts && grep -n "^export\|^import" src/a.ts`,
			`( cd 'LANE/ui' || exit; cat 'src/a.ts' 'src/b.ts' && grep '-n' '^export\|^import' 'src/a.ts' )`,
		},
		{`cd LANE/app && grep -n "x$" internal/store/db.go`, `( cd 'LANE/app' || exit; grep '-n' 'x$' 'internal/store/db.go' )`},
		{
			"cd LANE/app && grep -n =ls internal/store/db.go; echo ^x || echo none",
			"( cd 'LANE/app' || exit; grep '-n' '=ls' 'internal/store/db.go'; echo '^x' || echo 'none' )",
		},
		{
			"cd LANE/app\nls -la internal; wc -l internal/store/db.go; nl -ba internal/store/db.go | head -n 5 | sort -rn -k 1 | uniq -c",
			"( cd 'LANE/app' || exit; ls '-la' 'internal'; wc '-l' 'internal/store/db.go'; " +
				"nl '-ba' 'internal/store/db.go' | head '-n' '5' | sort '-rn' '-k' '1' | uniq '-c' )",
		},
		{
			"cd LANE/app && rg -n -g '*.go' x internal; sed -n -e 1,2p -e '5,$p' internal/store/db.go; grep -rn --include='*.go' x .",
			"( cd 'LANE/app' || exit; rg '-n' '-g' '*.go' 'x' 'internal'; sed '-n' '-e' '1,2p' '-e' '5,$p' 'internal/store/db.go'; " +
				"grep '-rn' '--include=*.go' 'x' '.' )",
		},
	} {
		cmd, want := strings.ReplaceAll(c[0], "LANE", lane), strings.ReplaceAll(c[1], "LANE", lane)

		d := judgeCall(cmd, laneCoder, env)
		if d.Verdict != Allow || d.Command != want {
			t.Errorf("%q:\n got %+v\nwant %s", cmd, d, want)
		}
	}
}

func TestLaneReadRefused(t *testing.T) {
	t.Parallel()

	env, lane := laneReadEnv(t)
	db := "internal/store/db.go"

	if d := judgeCall("cd "+lane+"/app && cat "+db, "item:1:reviewer:1", env); d.Verdict != Deny || d.Command != "" {
		t.Errorf("reviewer: %+v", d)
	}

	for _, cmd := range []string{
		"cd ROOT/app && cat x", "cd ROOT/_work/issues/lanes/i2 && cat x", "cd LANE/nope && cat x", "cd LANE/app/.. && cat x",
		"cd LANE/app | cat DB", "cd LANE/app 2>/dev/null | cat DB", "cd LANE/app || cat DB", "cd LANE/app 2>/dev/null || cat DB",
		"cd /dev/null | cat LANE/app/DB", "cd /dev/null || cat LANE/app/DB", "cd /dev/null && cat LANE/app/DB",
		"cd LANE/app && cd internal && cat store/db.go", "cd LANE/app && cat DB > LANE/out", "cd LANE/app && cat DB 2>&1",
		"cd LANE/app && cat DB >/dev/null", "cd LANE/app && cat DB 2>LANE/err",
		"cd LANE/app && cat -v DB", "cd LANE/app && grep --recursive x .", "cd LANE/app && grep --exclude-d=x y .",
		"cd LANE/app && sort --rev DB", "cd LANE/app && sed -i s/a/b/ DB", "cd LANE/app && sed -n 1w/tmp/x DB",
		"cd LANE/app && sed s/a/b/w/tmp/x DB", "cd LANE/app && sed s/a/b/e DB", "cd LANE/app && sed 1e DB",
		"cd LANE/app && sed -f DB STEPS", "cd LANE/app && sort -o out DB", "cd LANE/app && uniq DB out",
		"cd LANE/app && uniq internal/runner/*.go", "cd LANE/app && grep -R x .", "cd LANE/app && grep -f DB STEPS",
		"cd LANE/app && grep ROOT/s.go -e x", "cd LANE/app && rg ROOT --files", "cd LANE/app && cat DB -n",
		"cd LANE/app && rg --pre cat x .", "cd LANE/app && rg -L x .", "cd LANE/app && git log -1",
		"cd LANE/app && scripts/patrol issue show 1", "cd LANE/app && xargs cat", "cd LANE/app && env cat DB",
		"cd LANE/app && cat $(echo DB)", "cd LANE/app && cat ../../../s.go", "cd LANE/app && cat ROOT/s.go",
		"cd LANE/app && cat links/secret.go", "cd LANE/app/links && cat *.go", "cd LANE/app/dash && cat *.go",
		"cd LANE/app && grep x* DB", "cd LANE/app && grep -e x* DB", "cd LANE/app && grep -rn --include=*.go x .",
		"cd LANE/app && echo *", "cd LANE/app && cat ~/x", "cd LANE/app && cat **/*.go", "cd LANE/app && cat internal/store/d[b].go",
		"cd LANE/app && /bin/cat DB", "cd LANE/app && cat DB &", "cd LANE/app; for f in DB; do cat $f; done",
		"cd LANE/app && cat nothing*.go", "cd LANE/app && awk 1 DB", "cd LANE/app && head -c5x DB | sh",
		"cd /dev/null; cat DB", "cd /dev/null; ls", "cd /dev/null; grep -rn x", "cd /dev/null; rg --files",
		"cd /dev/null; grep x", "cd /dev/null; echo x | grep -r y", "cd /dev/null; cat LANE/app/internal/*/db.go | rg --files",
	} {
		cmd = strings.NewReplacer("LANE", lane, "ROOT", env.Root, "DB", db, "STEPS", "internal/runner/steps.go").Replace(cmd)

		if d := judgeCall(cmd, laneCoder, env); d.Verdict != Deny || d.Command != "" {
			t.Errorf("%q: %+v", cmd, d)
		}
	}
}

// laneHook runs BashHook for the lane coder on a Bash call whose tool input is the JSON object fields.
func laneHook(t *testing.T, env *Env, fields string, rec *recorder) map[string]any {
	t.Helper()

	var o, e bytes.Buffer

	in := `{"tool_name":"Bash","tool_input":{` + fields + `}}`
	if err := BashHook(t.Context(), strings.NewReader(in), &o, &e, rec, *env, laneCoder, func() string { return env.Root }); err != nil {
		t.Fatal(err)
	}

	var a map[string]map[string]any
	if err := json.Unmarshal(o.Bytes(), &a); err != nil {
		t.Fatalf("%q: %v", o.String(), err)
	}

	return a["hookSpecificOutput"]
}

func TestBashHookLaneReadRewrites(t *testing.T) {
	t.Parallel()

	env, lane := laneReadEnv(t)
	orig := "cd " + lane + "/app && cat internal/store/db.go"
	rec := &recorder{}

	out := laneHook(t, &env, fmt.Sprintf(`"command":%q,"description":"d","timeout":600000,"run_in_background":false`, orig), rec)

	want := map[string]any{
		"command": "( cd '" + lane + "/app' || exit; cat 'internal/store/db.go' )", "description": "d",
		"timeout": float64(600000), "run_in_background": false,
	}

	got, _ := out["updatedInput"].(map[string]any)
	if out["permissionDecision"] != Allow || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("answer %+v", out)
	}

	if len(rec.calls) != 1 || rec.calls[0].Command != orig || rec.calls[0].Verdict != Allow {
		t.Errorf("audit %+v", rec.calls)
	}
}

func TestBashHookLaneReadUnsandboxed(t *testing.T) {
	t.Parallel()

	env, lane := laneReadEnv(t)
	orig := "cd " + lane + "/app && cat internal/store/db.go"
	rec := &recorder{}

	for _, v := range []string{"true", "false"} {
		out := laneHook(t, &env, fmt.Sprintf(`"command":%q,"dangerouslyDisableSandbox":%s`, orig, v), rec)
		if out["permissionDecision"] != Deny || out["updatedInput"] != nil {
			t.Errorf("%s: %+v", v, out)
		}
	}

	calls := rec.calls
	for i := range calls {
		calls[i].ID = int64(i + 1)
	}

	base := func(string) Env { return env }

	for _, v := range Judge(calls, base) {
		if v.Verdict != Deny {
			t.Errorf("replayed %+v", v)
		}
	}

	calls[0].Env.Unsandboxed = false
	if v := Judge(calls[:1], base); v[0].Verdict != Allow {
		t.Errorf("without the flag %+v", v)
	}
}
