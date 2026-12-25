package patrol

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/arearun"
	"patrol/internal/launch"
	"patrol/internal/roles/rolestest"
	"patrol/internal/rollouts"
	"patrol/internal/session"
	"patrol/internal/tasks"
)

// resultPatrol is agentRoot whose conversations are kept in a temp dir.
func resultPatrol(t *testing.T) *Patrol {
	t.Helper()

	p := agentRoot(t)
	noErr(t, os.WriteFile(filepath.Join(p.paths.Root, ".claude", "settings.json"), []byte("{}"), 0o600))

	p.sessions = session.NewWith(p.paths, p.db, rolestest.Must(), session.NewModels().WithRoles(rolestest.Must()), &session.Profiles{
		Dirs: map[string]session.Profile{session.RoutePatrol: {ConfigDir: t.TempDir()}, session.RouteWork: {ConfigDir: t.TempDir()}}})
	p.tasks = tasks.New(p.paths, p.db, p.sessions, nil, nil)
	p.rollouts = rollouts.NewRepository(p.db)

	return p
}

// writeTranscript puts the log of the work conversation claudeID, run at the root, on disk.
func writeTranscript(t *testing.T, p *Patrol, claudeID string) {
	t.Helper()

	log := p.sessions.Transcript(&session.Session{Kind: session.KindChat, ClaudeID: claudeID, Profile: session.RouteWork, Cwd: p.paths.Root})
	noErr(t, os.MkdirAll(filepath.Dir(log), 0o755))
	noErr(t, os.WriteFile(log, []byte("{}\n"), 0o600))
}

// launchedDeep is an ended deep run of keeper with the report, launched on the conversation conv-d.
func launchedDeep(t *testing.T, p *Patrol, report string) area.Run {
	t.Helper()

	run, err := p.areaRuns().Start(t.Context(), "keeper", area.KindDeep, "h", nil)
	noErr(t, err)

	run.Result, run.Output = area.ResFindings, area.Output{Result: area.ResFindings, Report: report}
	noErr(t, p.areaRuns().End(t.Context(), &run))
	noErr(t, p.sessions.Launches().Note(t.Context(), &launch.Launch{Session: arearun.SessionName(&run), Kind: string(session.KindStep),
		ClaudeID: "conv-d", Profile: session.RouteWork, Expected: launch.Facts{Cwd: p.paths.Root}}))

	return run
}

// checkedRollout is a rollout with its 0m check finished, its conversation conv-r; the checks of later keep it running.
func checkedRollout(t *testing.T, p *Patrol, later ...rollouts.Offset) string {
	t.Helper()

	ctx, now := t.Context(), time.Unix(1000, 0)

	id, err := p.rollouts.Open(ctx, &rollouts.Deploy{Repo: "acme/x", Service: "x", Env: "prod", Ref: "v1.0.1", SHA: "abc"}, nil, now)
	noErr(t, err)
	noErr(t, p.rollouts.Wait(ctx, id))
	noErr(t, p.rollouts.Run(ctx, id, now, append([]rollouts.Offset{{Name: "0m"}}, later...)))
	noErr(t, p.rollouts.Converse(ctx, id, "conv-r", session.RouteWork))
	noErr(t, p.rollouts.Start(ctx, id, "0m", now))
	noErr(t, p.rollouts.Record(ctx, id, "0m", rollouts.OK, "error rate is flat", now, "pods 3/3"))

	return strconv.FormatInt(id, 10)
}

// writeReport puts the report queue-lag on disk.
func writeReport(t *testing.T, p *Patrol) {
	t.Helper()

	dir := filepath.Join(p.paths.Work, "tasks", "research", "queue-lag")
	noErr(t, os.MkdirAll(dir, 0o755))
	noErr(t, os.WriteFile(filepath.Join(dir, "report.md"), []byte("# Lag\n"), 0o600))
}

// chatScripts are the launch scripts of the chats p started.
func chatScripts(t *testing.T, p *Patrol) []string {
	t.Helper()

	scripts, err := filepath.Glob(filepath.Join(p.paths.Run, "launch", "chat-*.zsh"))
	noErr(t, err)

	return scripts
}

// wantResumes expects one chat started, on the conversation conv, and returns its name.
func wantResumes(t *testing.T, p *Patrol, conv string) string {
	t.Helper()

	scripts := chatScripts(t, p)
	if len(scripts) != 1 {
		t.Fatalf("launch scripts %v, want one", scripts)
	}

	data, err := os.ReadFile(scripts[0])
	noErr(t, err)

	if !strings.Contains(string(data), "'--resume' '"+conv+"'") {
		t.Errorf("the chat does not resume %s:\n%s", conv, data)
	}

	return strings.TrimSuffix(filepath.Base(scripts[0]), ".zsh")
}

// openedChat is what the new chat of a result got.
type openedChat struct{ prompt, title string }

// recordNewChat makes p open new chats as rows and returns the one opened.
func recordNewChat(t *testing.T, p *Patrol) func() openedChat {
	t.Helper()

	const chat = "chat-new"

	var prompt string

	p.newChat = func(ctx context.Context, _ session.ChatPick, text string, _ func(string) error) (string, error) {
		prompt = text

		return chat, p.sessions.Put(ctx, &session.Session{Name: chat, Kind: session.KindChat, State: session.StateRunning})
	}

	return func() openedChat {
		s, err := p.sessions.Get(t.Context(), chat)
		if err != nil || s == nil {
			return openedChat{}
		}

		return openedChat{prompt, s.Title}
	}
}

func TestResultChatFresh(t *testing.T) {
	t.Parallel()

	p := resultPatrol(t)
	writeReport(t, p)

	run := launchedDeep(t, p, "the event table grows")
	opened := recordNewChat(t, p)

	for _, tc := range []struct {
		arg, title string
		prompt     []string
	}{
		{"queue-lag research", "research: queue-lag", []string{"_work/tasks/research/queue-lag/report.md"}},
		{checkedRollout(t, p) + " rollout", "rollout: x prod v1.0.1", []string{"error rate is flat", "pods 3/3"}},
		{arearun.SessionName(&run) + " deep", "deep: keeper #" + strconv.FormatInt(run.ID, 10), []string{"the event table grows"}},
	} {
		// None of the conversations has a transcript.
		if err := p.ResultChat(t.Context(), tc.arg); !errors.Is(err, session.ErrNoConversation) {
			t.Errorf("continue %s: %v, want %v", tc.arg, err, session.ErrNoConversation)
		}

		noErr(t, p.ResultChat(t.Context(), tc.arg+" session=new"))

		got := opened()
		if got.title != tc.title {
			t.Errorf("%s opened %q, want %q", tc.arg, got.title, tc.title)
		}

		for _, want := range tc.prompt {
			if !strings.Contains(got.prompt, want) {
				t.Errorf("%s: no %q in the prompt %q", tc.arg, want, got.prompt)
			}
		}

		noErr(t, p.sessions.DeleteRow(t.Context(), "chat-new"))
	}
}

func TestResultChatContinues(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{resultResearch, resultRollout, resultDeep} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()

			p := resultPatrol(t)

			var arg, conv string

			switch kind {
			case resultResearch:
				arg, conv = "queue-lag", "conv-c"

				writeReport(t, p)
				noErr(t, p.sessions.KeepReport(t.Context(), arg, &session.Session{Name: "chat-gone", Kind: session.KindChat, ClaudeID: conv,
					Profile: session.RouteWork, Cwd: p.paths.Root}))
			case resultRollout:
				arg, conv = checkedRollout(t, p), "conv-r"
			case resultDeep:
				run := launchedDeep(t, p, "")
				arg, conv = arearun.SessionName(&run), "conv-d"
			}

			writeTranscript(t, p, conv)

			// No cmux to start in: the launch script is what the chat would run.
			if err := p.ResultChat(t.Context(), arg+" "+kind); errors.Is(err, session.ErrNoConversation) {
				t.Fatal(err)
			}

			wantResumes(t, p, conv)
		})
	}
}

func TestResultChatReopensTaskChat(t *testing.T) {
	t.Parallel()

	p, ctx := resultPatrol(t), t.Context()
	writeReport(t, p)

	chat := &session.Session{Name: session.TaskChatName("DEMO-1"), Kind: session.KindChat, Task: "DEMO-1", State: session.StateEnded,
		ClaudeID: "conv-c", Profile: session.RouteWork, Cwd: p.paths.Root}
	noErr(t, p.sessions.Put(ctx, chat))
	noErr(t, p.sessions.KeepReport(ctx, "queue-lag", chat))
	writeTranscript(t, p, "conv-c")

	// No cmux to start in: the launch script is what the chat would run.
	err := p.ResultChat(ctx, "queue-lag research")

	if len(chatScripts(t, p)) == 0 {
		t.Fatalf("nothing launched: %v", err)
	}

	if got := wantResumes(t, p, "conv-c"); got != chat.Name {
		t.Errorf("reopened as %s, want %s", got, chat.Name)
	}
}

func TestResultChatRunningRollout(t *testing.T) {
	t.Parallel()

	p := resultPatrol(t)
	id := checkedRollout(t, p, rollouts.Offset{Name: "30m", After: 30 * time.Minute})
	writeTranscript(t, p, "conv-r")

	if err := p.ResultChat(t.Context(), id+" rollout"); !errors.Is(err, session.ErrNoConversation) {
		t.Errorf("continue a running rollout: %v, want %v", err, session.ErrNoConversation)
	}

	if scripts := chatScripts(t, p); len(scripts) != 0 {
		t.Errorf("launched %v", scripts)
	}
}

func TestResultChatRefuses(t *testing.T) {
	t.Parallel()

	p := resultPatrol(t)
	run := launchedDeep(t, p, "")
	opened := recordNewChat(t, p)

	open, err := p.areaRuns().Start(t.Context(), "keeper", area.KindDeep, "h", nil)
	noErr(t, err)

	for _, arg := range []string{
		"queue-lag", "queue-lag epic session=new", "queue-lag research session=new", "../x research session=new", "x rollout session=new",
		"99 rollout session=new",
		arearun.SessionName(&run) + " deep session=new",  // no report
		arearun.SessionName(&open) + " deep session=new", // still runs
		"area:steward:" + strconv.FormatInt(run.ID, 10) + " deep session=new",
	} {
		if err := p.ResultChat(t.Context(), arg); err == nil || opened() != (openedChat{}) {
			t.Errorf("%q: error %v, opened %+v", arg, err, opened())
		}
	}
}
