package patrol

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	errorsfeature "patrol/features/errors"
	"patrol/internal/area"
	"patrol/internal/arearun"
	"patrol/internal/bus"
	"patrol/internal/session"
)

// endedMessageRun is keeper's message run on the message id, its claude ended with result in its log.
func endedMessageRun(t *testing.T, p *Patrol, id int64, result string) area.Run {
	t.Helper()

	ctx := t.Context()

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", []int64{id})
	noErr(t, err)

	name := arearun.SessionName(&run)
	noErr(t, p.areaRuns().SetSession(ctx, run.ID, name))
	noErr(t, p.sessions.Put(ctx, &session.Session{Name: name, Kind: session.KindStep, State: session.StateEnded,
		Cwd: p.paths.Root, ClaudeID: "c1"}))
	noErr(t, os.MkdirAll(filepath.Dir(p.areaLog(&run)), 0o755))
	noErr(t, os.WriteFile(p.areaLog(&run), []byte(result+"\n"), 0o600))

	run.Session = name

	return run
}

// resumedArgv waits for the resumed claude to exit and returns the argv it printed.
func resumedArgv(t *testing.T, p *Patrol, run *area.Run) string {
	t.Helper()

	for range 500 {
		argv, _ := os.ReadFile(p.areaLog(run))
		s, err := p.sessions.Get(t.Context(), run.Session)
		noErr(t, err)

		if s != nil && s.State == session.StateEnded && strings.Contains(string(argv), "carried out nothing") {
			return string(argv)
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatal("the run was not resumed")

	return ""
}

func reportOnly(id int64) string {
	return fmt.Sprintf(`{"type":"result","structured_output":{"result":"answer","report":"Q%d accepted"}}`, id)
}

func openRun(t *testing.T, p *Patrol, id int64) bool {
	t.Helper()

	open, err := p.areaRuns().Open(t.Context())
	noErr(t, err)

	for i := range open {
		if open[i].ID == id {
			return true
		}
	}

	return false
}

func TestSettleAreaRunResumesUnanswered(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	ctx := argvClaude(t, p)

	id, err := p.areaRuns().Say(ctx, "keeper", "steward", "tell the steward")
	noErr(t, err)

	run := endedMessageRun(t, p, id, reportOnly(id))
	noErr(t, p.areaRunner().Tick(ctx, false))

	if argv := resumedArgv(t, p, &run); !strings.Contains(argv, fmt.Sprintf("Q%d", id)) {
		t.Errorf("resume prompt without Q%d:\n%s", id, argv)
	}

	if !openRun(t, p, run.ID) {
		t.Error("the resumed run ended")
	}
}

func TestSettleAreaRunResumesUnfitReply(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	ctx := argvClaude(t, p)

	id, err := p.areaRuns().Say(ctx, "keeper", "steward", "tell the steward")
	noErr(t, err)

	run := endedMessageRun(t, p, id, fmt.Sprintf(
		`{"type":"result","structured_output":{"result":"answer","report":"r","replies":{"%d":{"verdict":"read"}}}}`, id))
	noErr(t, p.areaRunner().Tick(ctx, false))

	why := fmt.Sprintf(`Q%d: %v "read"`, id, bus.ErrVerdict)
	if argv := resumedArgv(t, p, &run); !strings.Contains(argv, why) {
		t.Errorf("resume prompt without %s:\n%s", why, argv)
	}

	if !openRun(t, p, run.ID) {
		t.Error("the resumed run ended")
	}
}

func TestSettleAreaRunSecondMissFails(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	ctx := argvClaude(t, p)

	var buf bytes.Buffer

	p.board.SetLogger(slog.New(slog.NewTextHandler(&buf, nil)))

	id, err := p.areaRuns().Say(ctx, "keeper", "steward", "tell the steward")
	noErr(t, err)

	_, err = p.db.ExecContext(ctx, `UPDATE delivery SET attempts = 1 WHERE id = ?`, id)
	noErr(t, err)

	run := endedMessageRun(t, p, id, reportOnly(id))
	noErr(t, p.areaRunner().Tick(ctx, false))
	resumedArgv(t, p, &run)

	noErr(t, os.WriteFile(p.areaLog(&run), []byte(reportOnly(id)+"\n"), 0o600))
	noErr(t, p.areaRunner().Tick(ctx, false))

	if openRun(t, p, run.ID) {
		t.Fatal("the run was resumed twice")
	}

	var transport string
	noErr(t, p.db.QueryRowContext(ctx, `SELECT transport FROM delivery WHERE id = ?`, id).Scan(&transport))

	if transport != "failed" {
		t.Errorf("delivery %d is %s, want failed", id, transport)
	}

	want := fmt.Sprintf("delivery %d to keeper failed: area run #%d", id, run.ID)
	if !strings.Contains(buf.String(), want) {
		t.Errorf("log lacks %q:\n%s", want, buf.String())
	}
}

// A resumed run that gives no answer settles with its first one.
func TestSettleAreaRunResumedWithoutAnswerKeepsFirst(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	ctx := argvClaude(t, p)

	id, err := p.areaRuns().Say(ctx, "keeper", "steward", "tell the steward")
	noErr(t, err)

	run := endedMessageRun(t, p, id, reportOnly(id))
	noErr(t, p.areaRunner().Tick(ctx, false))
	resumedArgv(t, p, &run)

	again := &Patrol{manifest: testManifest(), db: p.db, paths: p.paths, sessions: p.sessions, previews: p.previews, tracker: p.tracker, board: p.board, cfg: p.cfg}
	again.Use(errorsfeature.New(again, errorsfeature.Config{}).Module())
	useTeam(again)
	useLoop(again, "")
	noErr(t, again.areaRunner().Tick(ctx, false))

	list, err := again.areaRuns().Of(ctx, "keeper", 1)
	noErr(t, err)

	if len(list) != 1 || list[0].Ended == 0 || list[0].Result != area.ResAnswer ||
		list[0].Output.Report != fmt.Sprintf("Q%d accepted", id) {
		t.Fatalf("run %+v, want it ended with its first answer", list)
	}

	if first, ferr := again.areaRuns().FirstOutput(ctx, run.ID); ferr != nil || first != nil {
		t.Errorf("first output %+v, %v after the end, want none", first, ferr)
	}
}

func TestResumedRunTimesItsOwnSession(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	ctx := t.Context()

	run, err := p.areaRuns().Start(ctx, "keeper", area.KindMessage, "h", nil)
	noErr(t, err)
	noErr(t, p.areaRuns().SetFirstOutput(ctx, run.ID, &area.Output{}))

	s := &session.Session{StartedAt: time.Now().Unix()}

	if age, aerr := p.areaRunner().SessionAge(ctx, &run, s, time.Hour); aerr != nil || age > time.Minute {
		t.Errorf("resumed run age %v, %v, want its session's", age, aerr)
	}

	if age, aerr := p.areaRunner().SessionAge(ctx, &area.Run{ID: run.ID + 1}, s, time.Hour); aerr != nil || age != time.Hour {
		t.Errorf("run age %v, %v, want the run's", age, aerr)
	}
}
