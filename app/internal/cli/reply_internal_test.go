package cli

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"patrol/internal/app"
	"patrol/internal/bus"
	"patrol/internal/session"
)

// replyApp is an app with the planner K-1 and a second session K-2.
func replyApp(t *testing.T) *app.App {
	t.Helper()

	a := stewardApp(t, "")

	for _, name := range []string{"K-1", "K-2"} {
		if err := a.Sessions.Put(t.Context(), &session.Session{Name: name, Kind: session.KindPlanner, State: session.StateRunning}); err != nil {
			t.Fatal(err)
		}
	}

	return a
}

// delivered puts a delivered action to recipient from the user and returns its id.
func delivered(t *testing.T, a *app.App, recipient string) int64 {
	t.Helper()

	id, err := bus.Insert(t.Context(), a.DB, &bus.Row{At: 1, Channel: bus.ChannelSession, Recipient: recipient, Sender: "user",
		Blocks: bus.TextBlocks("do it"), Expects: bus.ExpectsAnswer, Kind: bus.KindAction, Transport: bus.TransportDelivered})
	if err != nil {
		t.Fatal(err)
	}

	return id
}

// repliesTo is the transport, conversation and the replies' bodies of row id, space-joined.
func repliesTo(t *testing.T, a *app.App, id int64) string {
	t.Helper()

	var got string

	err := a.DB.QueryRowContext(t.Context(), `SELECT d.transport || ' ' || coalesce(d.reason, '') || '|' ||
		coalesce((SELECT group_concat(r.recipient || ':' || r.body) FROM delivery r WHERE r.reply_to = d.id OR r.cause_delivery = d.id), '')
		FROM delivery d WHERE d.id = ?`, id).Scan(&got)
	if err != nil {
		t.Fatal(err)
	}

	return got
}

func TestReplyCmd(t *testing.T) {
	t.Setenv(session.Env, "K-1")

	a := replyApp(t)
	file := filepath.Join(a.Paths.Work, "r.md")

	if err := os.WriteFile(file, []byte("from file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		cmd  ReplyCmd
		want string
	}{
		{"answered from -f", ReplyCmd{File: file}, "read |user:from file"},
		{"answered from text", ReplyCmd{Text: []string{"all", "done"}}, "read |user:all done"},
		{"refused", ReplyCmd{Refuse: "no"}, "read refused: no|user:no"},
		{"closed", ReplyCmd{Close: "stale"}, "read closed: stale|"},
		{"forwarded", ReplyCmd{Forward: "K-2", Text: []string{"yours"}}, "read forwarded: K-2|K-2:do it\n\nK-1: yours"},
	} {
		id := delivered(t, a, "K-1")
		c.cmd.ID = id

		var err error

		captureStdout(t, func() { err = c.cmd.Run(&Ctx{Context: t.Context(), app: a}) })

		if err != nil {
			t.Errorf("%s: %v", c.name, err)

			continue
		}

		if got := repliesTo(t, a, id); got != c.want {
			t.Errorf("%s: %q; want %q", c.name, got, c.want)
		}
	}
}

func TestReplyCmdOptionRefFact(t *testing.T) {
	t.Setenv(session.Env, "K-1")

	a := replyApp(t)
	q := bus.Blocks{Question: &bus.QuestionBlock{Text: "which?", Options: []bus.Option{{Key: "a", Label: "A"}, {Key: "b", Label: "B"}}}}

	ask := func() int64 {
		id, err := bus.Insert(t.Context(), a.DB, &bus.Row{At: 1, Channel: bus.ChannelSession, Recipient: "K-1", Sender: "user",
			Blocks: q, Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered})
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	run := func(cmd *ReplyCmd) error {
		var err error

		captureStdout(t, func() { err = cmd.Run(&Ctx{Context: t.Context(), app: a}) })

		return err
	}

	id := ask()
	if err := run(&ReplyCmd{ID: id, Option: "b", Ref: []string{"item:12"}, Fact: []string{"k=v"}}); err != nil {
		t.Fatal(err)
	}

	var blocks string
	if err := a.DB.QueryRowContext(t.Context(), `SELECT blocks ->> '$.answer.option' || ' ' || (blocks ->> '$.refs[0].kind') || ':' ||
		(blocks ->> '$.refs[0].id') || ' ' || (blocks ->> '$.facts.k') FROM delivery WHERE reply_to = ?`, id).Scan(&blocks); err != nil {
		t.Fatal(err)
	}

	if blocks != "b item:12 v" {
		t.Errorf("reply blocks %q; want the option, the ref and the fact", blocks)
	}

	for name, cmd := range map[string]*ReplyCmd{
		"foreign key": {Option: "c"},
		"bad kind":    {Option: "a", Ref: []string{"nothing:1"}},
		"no colon":    {Option: "a", Ref: []string{"item"}},
		"no equals":   {Option: "a", Fact: []string{"k"}},
	} {
		cmd.ID = ask()

		var exit exitError
		if err := run(cmd); !errors.Is(err, errUsage) && (!errors.As(err, &exit) || exit.code != exitUsage) {
			t.Errorf("%s: %v; want a usage error", name, err)
		}

		if got := repliesTo(t, a, cmd.ID); got != "delivered |" {
			t.Errorf("%s: row %q; want it untouched", name, got)
		}
	}
}

func TestReplyCmdRead(t *testing.T) {
	t.Setenv(session.Env, "K-1")

	a := replyApp(t)

	row := func() int64 {
		id, err := bus.Insert(t.Context(), a.DB, &bus.Row{At: 1, Channel: bus.ChannelSession, Recipient: "K-1", Sender: "user",
			Blocks: bus.TextBlocks("fyi"), Expects: bus.ExpectsAnswer, Transport: bus.TransportDelivered})
		if err != nil {
			t.Fatal(err)
		}

		return id
	}

	id := row()

	var err error

	captureStdout(t, func() { err = (&ReplyCmd{ID: id, Read: true}).Run(&Ctx{Context: t.Context(), app: a}) })

	if err != nil {
		t.Fatal(err)
	}

	if got, want := repliesTo(t, a, id), "read |"; got != want {
		t.Errorf("read row %q; want %q", got, want)
	}

	withText := row()

	cmd := &ReplyCmd{ID: withText, Read: true, Text: []string{"x"}}

	captureStdout(t, func() { err = cmd.Run(&Ctx{Context: t.Context(), app: a}) })

	if !errors.Is(err, errUsage) {
		t.Errorf("--read with a text: %v; want a usage error", err)
	}

	if got := repliesTo(t, a, withText); got != "delivered |" {
		t.Errorf("row after the refusal: %q; want it untouched", got)
	}
}

func TestReplyCmdRefuses(t *testing.T) {
	t.Setenv(session.Env, "K-1")

	a := replyApp(t)
	mine, theirs := delivered(t, a, "K-1"), delivered(t, a, "K-2")

	for _, c := range []struct {
		name string
		cmd  ReplyCmd
		env  string
	}{
		{"two verdicts", ReplyCmd{ID: mine, Refuse: "no", Close: "stale"}, "K-1"},
		{"text and refuse", ReplyCmd{ID: mine, Refuse: "no", Text: []string{"x"}}, "K-1"},
		{"no verdict", ReplyCmd{ID: mine}, "K-1"},
		{"another session's row", ReplyCmd{ID: theirs, Close: "stale"}, "K-1"},
		{"forward to nobody", ReplyCmd{ID: mine, Forward: "nobody"}, "K-1"},
		{"no session", ReplyCmd{ID: mine, Close: "stale"}, ""},
	} {
		t.Setenv(session.Env, c.env)

		var err error

		captureStdout(t, func() { err = c.cmd.Run(&Ctx{Context: t.Context(), app: a}) })

		var ee exitError

		if !errors.Is(err, errUsage) && (!errors.As(err, &ee) || ee.code != exitUsage) {
			t.Errorf("%s: %v; want a usage error", c.name, err)
		}
	}

	for _, id := range []int64{mine, theirs} {
		if got := repliesTo(t, a, id); got != "delivered |" {
			t.Errorf("row %d after the refusals: %q; want it untouched", id, got)
		}
	}
}
