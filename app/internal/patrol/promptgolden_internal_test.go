package patrol

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/card"
	"patrol/internal/leader"
	"patrol/internal/proc"
	"patrol/internal/repotest"
	"patrol/internal/roles"
	"patrol/internal/roles/rolestest"
	"patrol/internal/tasks"
)

var shaRe = regexp.MustCompile(`\b[0-9a-f]{40}\b`)

// promptPatrol is the fixture of the prompt goldens: leaders' config, tasks and a git root with one commit.
func promptPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := instructedPatrol(t)
	p.cfg.Leaders = *leader.DefaultConfig()
	p.cards = card.New(&card.Config{}, p.paths, p.db)
	p.tasks = tasks.New(p.paths, p.db, p.sessions, nil, p.cards)

	_, err := p.db.ExecContext(t.Context(), `INSERT INTO board_figure (leader, name, day, sum, n)
		VALUES ('steward', 'own-time-ui', unixepoch() / 86400 * 86400, 258, 10), ('steward', 'queue-growth', unixepoch() / 86400 * 86400, 3, 5),
			('steward', 'bugs', unixepoch() / 86400 * 86400, 1, 10)`)
	noErr(t, err)

	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "init"}} {
		_, err := proc.Git(t.Context(), p.paths.Root, args...)
		noErr(t, err)
	}

	return p
}

// briefAgents are the agents with an area or leader role, each with its built-in area.
func briefAgents(t *testing.T) []area.Area {
	t.Helper()

	var out []area.Area

	all := agents.All()
	for i := range all {
		ag := &all[i]
		if !slices.Contains(ag.Roles, agents.RoleArea) && !slices.Contains(ag.Roles, agents.RoleLeader) {
			continue
		}

		a, ok := area.Builtin().Get(ag.Name)
		if !ok {
			t.Fatalf("%s: no built-in area", ag.Name)
		}

		out = append(out, a)
	}

	return out
}

func goldenText(p *Patrol, got string) string {
	return shaRe.ReplaceAllString(strings.ReplaceAll(got, p.paths.Root, "ROOT"), "SHA")
}

func TestAreaPromptGolden(t *testing.T) {
	repotest.Contract(t)
	t.Parallel()

	p, ctx := promptPatrol(t), t.Context()
	p.previewStart = func(context.Context, string, bool) (string, string, error) { return "", "http://m/patrol", nil }
	p.dumpMainStart = func(context.Context, string) (string, error) { return "http://d/patrol", nil }

	msgs := []area.Message{{ID: 1, Author: "user", Body: "hi"}}

	for _, a := range briefAgents(t) {
		for _, kind := range []string{area.KindCall, area.KindDeep, area.KindMessage} {
			got, err := p.areaBrief().Prompt(ctx, &a, &area.Run{ID: 1, Area: a.Agent, Kind: kind}, msgs)
			if err != nil {
				t.Fatalf("%s %s: %v", a.Agent, kind, err)
			}

			wantGolden(t, filepath.Join("testdata", "prompts", a.Agent+"."+kind+".txt"), goldenText(p, got))
		}
	}
}

func TestDesignerPromptNamesOnlyRowCommands(t *testing.T) {
	t.Parallel()

	p, ctx := promptPatrol(t), t.Context()
	p.previewStart = func(context.Context, string, bool) (string, string, error) { return "", "http://m/patrol", nil }
	p.dumpMainStart = func(context.Context, string) (string, error) { return "http://d/patrol", nil }

	a, ok := area.Builtin().Get(agentDesigner)
	if !ok {
		t.Fatal("no designer area")
	}

	row := rolestest.Must().For(agentDesigner, roles.Area)
	command := regexp.MustCompile("`(?:scripts/)?patrol ([^`]+)`")

	for _, kind := range []string{area.KindCall, area.KindDeep, area.KindMessage} {
		got, err := p.areaBrief().Prompt(ctx, &a, &area.Run{ID: 1, Area: a.Agent, Kind: kind}, []area.Message{{ID: 1, Author: "user", Body: "hi"}})
		noErr(t, err)

		for _, m := range command.FindAllStringSubmatch(got, -1) {
			if !row.Runs(strings.Fields(m[1])) {
				t.Errorf("%s: the prompt names %s, which the row lacks", kind, m[0])
			}
		}
	}
}

func TestChatBriefGolden(t *testing.T) {
	t.Parallel()
	repotest.Contract(t)

	p, ctx := promptPatrol(t), t.Context()
	p.cfg.Areas = area.Builtin()
	p.previewStart = func(context.Context, string, bool) (string, string, error) {
		t.Error("a chat brief started a preview")

		return "", "", nil
	}
	p.dumpMainStart = func(context.Context, string) (string, error) {
		t.Error("a chat brief started a dump page")

		return "", nil
	}

	runs := p.areaRuns()

	for _, a := range briefAgents(t) {
		_, err := runs.SayAnswer(ctx, a.Agent, "user", "queued question")
		noErr(t, err)
		_, err = runs.SayOnce(ctx, a.Agent, patrolName, "a notice", bus.Topic{}, bus.ExpectsNone)
		noErr(t, err)

		got, ok, err := p.chatBrief(ctx, a.Agent, 1)
		if err != nil || !ok {
			t.Fatalf("%s: %v %v", a.Agent, ok, err)
		}

		for _, want := range []string{"queued question", "a notice", "scripts/patrol agent act -f FILE", "`replies`"} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: the brief lacks %q", a.Agent, want)
			}
		}

		for _, off := range []string{"`subscribe`", "landed_checked", "Next run:", "Follow your", "patrol reply", "session saved"} {
			if strings.Contains(got, off) {
				t.Errorf("%s: the brief holds %q", a.Agent, off)
			}
		}

		wantGolden(t, filepath.Join("testdata", "prompts", a.Agent+".chat.txt"), goldenText(p, got))
	}

	if due, err := p.areaBrief().DailyDue(ctx, leader.Foreman); err != nil || !due {
		t.Errorf("the foreman's brief took its daily lists: due %v, %v", due, err)
	}

	if _, ok, err := p.chatBrief(ctx, agentCoder, 1); ok || err != nil {
		t.Errorf("the coder, which has no area, got a brief: %v", err)
	}
}

// wantGolden compares got with the golden file at path, rewriting it under -update.
func wantGolden(t *testing.T, path, got string) {
	t.Helper()

	if *updateSchema {
		noErr(t, os.MkdirAll(filepath.Dir(path), 0o750))
		noErr(t, os.WriteFile(path, []byte(got), 0o600))

		return
	}

	want, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("%s: %v; rerun with -update", path, err)

		return
	}

	if got != string(want) {
		t.Errorf("%s: the prompt changed; review it and rerun with -update:\n%s", path, got)
	}
}
