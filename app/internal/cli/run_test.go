package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"patrol/internal/app"
	"patrol/internal/checkout/lane/lanetest"
	"patrol/internal/config"
	"patrol/internal/session"
)

var errNoConfig = errors.New("no config in this test")

// runArgs parses args through the command tree and runs the command against a; a parse failure is a usage exit.
func runArgs(t *testing.T, a *app.App, args ...string) error {
	t.Helper()

	return runCaller(t.Context(), t, a, nil, nil, args...)
}

// runArgsCtx is runArgs under ctx.
func runArgsCtx(ctx context.Context, t *testing.T, a *app.App, args ...string) error {
	t.Helper()

	return runCaller(ctx, t, a, nil, nil, args...)
}

// runAs is runArgs in the session, "" for none, whatever PATROL_SESSION says.
func runAs(t *testing.T, a *app.App, sess string, args ...string) error {
	t.Helper()

	return runCaller(t.Context(), t, a, &caller{session: sess}, nil, args...)
}

// runOwn is runArgs in the user's own terminal, whatever runs the test.
func runOwn(t *testing.T, a *app.App, args ...string) error {
	t.Helper()

	return runCaller(t.Context(), t, a, &caller{}, &terminal{tty: true}, args...)
}

func runCaller(ctx context.Context, t *testing.T, a *app.App, as *caller, term *terminal, args ...string) error {
	t.Helper()

	var cli CLI

	k, err := newParser(&cli)
	if err != nil {
		t.Fatal(err)
	}

	kctx, code, err := parse(k, args)
	if kctx == nil {
		return exitError{fmt.Errorf("%w: %w (exit %d)", errUsage, err, code), exitUsage}
	}

	kctx.Bind(&Ctx{Context: ctx, app: a, as: as, term: term, Parser: func() (*config.YAML, error) { return nil, errNoConfig }}, &cli.Steward)

	return kctx.Run()
}

func TestCtxCaller(t *testing.T) {
	own, other := lanetest.Dir(t), lanetest.Dir(t)

	t.Setenv(session.Env, "item:7:coder:1")
	t.Chdir(own)

	check := func(name string, k *Ctx, wantSession, wantActor, wantDir string) {
		t.Helper()

		who := k.caller()

		dir, err := who.getwd()
		if err == nil {
			dir, err = filepath.EvalSymlinks(dir)
		}

		if err != nil || dir != wantDir || who.session != wantSession || who.actor() != wantActor {
			t.Errorf("%s: session %q, actor %q, dir %q, %v; want %q, %q, %q", name, who.session, who.actor(), dir, err,
				wantSession, wantActor, wantDir)
		}
	}

	check("the process", &Ctx{}, "item:7:coder:1", "item:7:coder:1", own)
	check("no session passed", &Ctx{as: &caller{dir: other}}, "", userSender, other)
	check("a passed session", &Ctx{as: &caller{session: "chat-a"}}, "chat-a", "chat-a", own)
}

// TestEveryCommandParses parses each documented command line; a line that kong refuses is a syntax the docs teach in vain.
func TestEveryCommandParses(t *testing.T) {
	t.Parallel()

	const (
		url = "https://git.example.com/g/p/-/merge_requests/7"
		row = "DEMO-1 group/repo feature-x"
	)

	for _, line := range []string{
		"run",
		"claude --resume x",
		"cmux mcp --session s --workspace w",
		"send start DEMO-1",
		"send steward-duty recheck",
		"task start DEMO-1",
		"task start DEMO-1 look at the page",
		"task ask DEMO-1",
		"task ask DEMO-1 -f _work/tasks/DEMO-1/ask.json",
		"task new DEMO-1",
		"task new NOTASK-fix a title",
		"task set DEMO-1 title New",
		"task set DEMO-1 epic",
		"task set DEMO-1 jira-synced",
		"task clear DEMO-1",
		"task stop DEMO-1",
		"task restart DEMO-1",
		"task purge DEMO-1",
		"task purge DEMO-1 --keep-mr",
		"task release DEMO-1",
		"task show DEMO-1",
		"task resume DEMO-1",
		"task sync",
		"task log DEMO-1",
		"task log DEMO-1 5",
		"task share DEMO-1 a.png b.png",
		"task share DEMO-1 -m note a.png",
		"task share DEMO-1 -m note",
		"flow",
		"version",
		"preview",
		"preview --keep",
		"preview --for 15m 127.0.0.1:1",
		"preview --beside",
		"preview stop",
		"preview stop --beside",
		"epic sync DEMO-9",
		"work commit DEMO-1 tasks/epics/DEMO-9",
		"local init",
		"local commit a.md b.md",
		"worktree add " + row,
		"worktree forget " + row,
		"worktree forget " + row + " --worktree",
		"worktree forget " + row + " --worktree --discard",
		"worktree prune",
		"worktree prune --apply",
		"worktree prune --apply --discard a --discard b",
		"propose Makefile -f _work/tasks/DEMO-1/Makefile -m why",
		"propose config.yml -f x -m why --task DEMO-1",
		"propose /home/u/.claude/settings.json -f x -m why --issue 5",
		"proposal",
		"proposal list --all DEMO-1",
		"proposal show 3",
		"proposal apply 3",
		"proposal withdraw 3 --task DEMO-1",
		"prompt render coder part-code",
		"prompt render keeper deep --from /tmp/x",
		"config check",
		"config check -f x.yml",
		"repos-sync",
		"repos-sync repo other",
		"repos-refresh repo",
		"check",
		"check DEMO-1",
		"ship plan DEMO-1",
		"review",
		"review list",
		"review rule",
		"review rule add --authors ann,bob --repos pictures comment",
		"review rule edit 3 --authors ann comment",
		"review rule drop 3",
		"rollout",
		"rollout list",
		"rollout show 3",
		"rollout record 3 smoke ok all fine",
		"rollout record 3 smoke off it broke",
		"rollout record 3 smoke ok all fine --point pods --point logs",
		"rollout tail 3",
		"rollout cancel 3",
		"make target",
		"make /work/tree target",
		"devkube up /work/tree",
		"devkube up /work/tree --tools --set a=b --set c=d",
		"devkube deploy /work/tree --tools --host-path --set a=b",
		"devkube down /work/tree --tools",
		"devkube up /work/tree --full",
		"devkube deploy /work/tree --full",
		"devkube down /work/tree --full",
		"devkube status",
		"devkube kind-load img:tag",
		"devkube http 18080 /health -X POST -H K:V -H A:B -d {}",
		"devkube grpc 18080 pkg.Service/Method -H K:V -d {}",
		"mr DEMO-1",
		"mr rebase " + url,
		"jira me",
		"jira get DEMO-1",
		"jira search project=X",
		"jira search project=X 5",
		"jira transitions DEMO-1",
		"tasks",
		"tasks jira",
		"say DEMO-1:repo hello there",
		"say DEMO-1 -f msg.md",
		"chat done",
		"chat done DEMO-1",
		"chat done -f msg.md",
		"chat research some-slug",
		"research delete some-slug",
		"session started DEMO-1 4242",
		"session saved",
		"session refuse reason",
		"session delete DEMO-1 --after 5s",
		"session delete DEMO-1 --after 5s --park",
		"hook session-start",
		"hook session-end",
		"hook prompt",
		"hook stop",
		"hook bash",
		"hook browser",
		"hook ran",
		"bundle entry",
		"bundle entry --from _work/issues/lanes/i1",
		"hook jira",
		"hook clear-now DEMO-1",
		"audit",
		"audit all",
		"audit allow 5",
		"audit --agent coder --kind logs",
		"audit all --target test-stage --status unknown --text kubectl",
		"calls sidebar shot demo",
		"calls sidebar shot demo --limit 5",
		"log",
		"log --level warn --since 2h",
		"log --item 1385 --limit 50",
		"log --json --key disk",
		"issue",
		"issue list",
		"issue list all",
		"issue list closed",
		"issue list --since 350",
		"issue list all --since #350 --last 20",
		"issue list --last 20",
		"issue all",
		"issue add some text",
		"issue add -k bug -t DEMO-1 -i a.png -i b.png text",
		"issue add -f issue.md",
		"issue show 1",
		"issue show --json 1 #2",
		"issue show --docs 1",
		"issue watch",
		"issue watch --json",
		"item ask 1",
		"item ask --json 1",
		"issue find a b",
		"issue overlap 5 app/x.go",
		"issue groups",
		"issue merge 1 2",
		"issue comment 1 some text",
		"issue comment 1 --by lead --reply 3 some text",
		"issue comment 1 -f c.md",
		"issue retry 1",
		"issue retry 1 review",
		"issue close 1 wontfix not worth it",
		"part show 1",
		"part show --json 1 #2",
		"part comment 1 some text",
		"part comment 1 -f c.md",
		"part retry 1",
		"part retry 1 draft -m x",
		"part stop 1",
		"part close 1",
		"part link " + row + " https://gl.test/g/x/-/merge_requests/1",
		"review show 1",
		"review show --json 1 #2",
		"review comment 1 --by inspector --reply 3 some text",
		"review comment 1 -f c.md",
		"review retry 1",
		"review retry 1 post",
		"item answer 4 yes with a note",
		"item resume 4",
		"instruction",
		"instruction list",
		"instruction list repo",
		"instruction show 1",
		"instruction add -t tasks.request some instruction",
		"instruction add -t tasks.request -r acme/pictures --ask-off some instruction",
		"instruction add -t tasks.request -r pictures -r lesson -f instruction.md",
		"instruction take 1 DEMO-1 repo a note",
		"instruction ask-off 1 it is done",
		"instruction ask-off 1 --repo repo it is done",
		"instruction ask-off 1 -f done.md",
		"security",
		"checks",
		"checks run",
		"checks profile ./internal/cli",
		"checks profile ./internal/cli --base abc1234 --mode serial",
		"checks vitest src/a.test.ts",
		"checks times",
		"checks times --last 10",
		"checks code",
		"checks code -n 5 --after 2026-11-01",
		"checks wall",
		"checks main",
		"checks main -n 5",
		"checks sample",
		"checks sample --started-after 2026-11-01 -n 20",
		"checks sample --after-land abc1234",
		"checks stress ./internal/patrol --run TestX",
		"checks stress ./internal/patrol --tests TestA,TestB",
		"checks stress ./internal/patrol --run TestX --count 3 --parallel 8 --race",
		"checks lint ./internal/cli",
		"checks lint ./internal/cli ./internal/proc/...",
		"tests touched",
		"checks wall -n 5",
		"checks wall --pkg internal/runner -n 5",
		"checks wall --pkg internal/runner --triggers -n 5",
		"checks wall --after 2026-11-01 -n 10 --oldest",
		"checks times --after 2026-11-01 -n 10 --oldest",
		"checks wall --after 2026-11-01 --before 2026-11-02T12:00:00Z",
		"sidebar install",
		"sidebar install --force",
		"sidebar shot demo --out _work/shots",
		"testoverlap ./internal/cli",
		"feature generate",
		"localtest dotfiles",
		"localtest dotfiles --run TestX",
		"sidebar shot demo --out _work/shots --from _work/issues/lanes/i1",
		"area", "area list", "job runs keeper -n 5", "area say keeper why so slow", "area show keeper",
		"area asks", "area answer 3 done", "area answer 3 reply it is done", "area clear keeper", "stats -d 3 -b task", "stats-stored -d 3 -b cause", "issue staffing -d 9",
		"steward debrief",
		"steward debrief DEMO-1",
		"steward debrief DEMO-1 done",
		"intake",
		"health steward",
		"health steward --job",
		"intake foreman on",
		"task design DEMO-1 -f _work/tasks/DEMO-1/design.json",
		"intake steward off",
		"power",
		"power on docker",
		"power start kind",
		"power stop docker",
		"steward -l lane1 preview",
		"steward -l lane1 preview --dev",
		"steward -l lane1 preview stop",
	} {
		var cli CLI

		k, err := newParser(&cli)
		if err != nil {
			t.Fatal(err)
		}

		if kctx, _, err := parse(k, strings.Fields(line)); kctx == nil {
			t.Errorf("%q: %v", line, err)
		}
	}
}

func TestRolloutRecordPointKeepsComma(t *testing.T) {
	t.Parallel()

	var cli CLI

	k, err := newParser(&cli)
	if err != nil {
		t.Fatal(err)
	}

	args := []string{"rollout", "record", "3", "smoke", "ok", "fine", "--point", "pods: 2, ready", "--point", "logs"}
	if kctx, _, err := parse(k, args); kctx == nil || !slices.Equal(cli.Rollout.Record.Point, []string{"pods: 2, ready", "logs"}) {
		t.Fatalf("points %q: %v", cli.Rollout.Record.Point, err)
	}
}

func TestTaskSetEmptyValueClears(t *testing.T) {
	t.Parallel()

	var cli CLI

	k, err := newParser(&cli)
	if err != nil {
		t.Fatal(err)
	}

	if kctx, _, err := parse(k, []string{"task", "set", "DEMO-1", "epic", ""}); kctx == nil || cli.Task.Set.Value == nil || *cli.Task.Set.Value != "" {
		t.Fatalf("an empty value is not a value: %v, %+v", err, cli.Task.Set)
	}
}
