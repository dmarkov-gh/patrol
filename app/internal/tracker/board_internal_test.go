package tracker

import (
	"errors"
	"testing"

	"patrol/internal/bus"
)

func TestIssueFeedUncapped(t *testing.T) {
	t.Parallel()

	s, ctx := newStore(t), t.Context()
	id := working(t, s)

	for range eventsPerItem + 5 {
		noErr(t, s.Problem(ctx, id, RolePatrol, "again"))
	}

	capped, err := s.Issue(ctx, id)
	if err != nil || len(capped.Events) != eventsPerItem {
		t.Fatalf("Issue holds %d events, %v; want the newest %d", len(capped.Events), err, eventsPerItem)
	}

	feed, err := s.IssueFeed(ctx, id)
	if err != nil || len(feed.Events) < eventsPerItem+5 || feed.Events[0].Seq >= capped.Events[0].Seq {
		t.Fatalf("IssueFeed holds %d events, %v; want every one", len(feed.Events), err)
	}

	if _, err = s.IssueFeed(ctx, id+99); !errors.Is(err, ErrNoItem) {
		t.Errorf("an unknown issue: %v", err)
	}
}

// talkRows are the ids of the deliveries about one item, each with the user's answer but the open action.
type talkRows struct{ ask, action, open, comment int64 }

func talkAbout(t *testing.T, s *Store, id int64) talkRows {
	t.Helper()

	ctx := t.Context()

	put := func(r *bus.Row) int64 {
		r.Item, r.At, r.Expects = id, 5, bus.ExpectsAnswer

		n, err := bus.Insert(ctx, s.db, r)
		noErr(t, err)

		return n
	}

	reply := func(to int64, key, text string) {
		_, err := bus.Reply(ctx, s.db, &bus.ReplyRow{At: 9, Channel: bus.ChannelRun, From: AuthorUser, To: RoleSteward,
			Key: key, ReplyTo: to, Item: id, Payload: `{"text":"` + text + `"}`, Transport: bus.TransportRead})
		noErr(t, err)
	}

	var rows talkRows

	rows.ask = put(&bus.Row{Channel: bus.ChannelNote, Recipient: AuthorUser, Sender: RoleSteward, Kind: bus.KindQuestion,
		Transport: bus.TransportDelivered, Payload: `{"step":4}`,
		Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "land?", Options: []bus.Option{{Key: "A", Label: "ok", Action: "approve"}}}}})
	reply(rows.ask, "A", "yes")

	rows.action = put(&bus.Row{Channel: bus.ChannelNote, Recipient: AuthorUser, Sender: "keeper", Kind: bus.KindAction,
		Transport: bus.TransportDelivered, Payload: `{"bind":"after:land"}`, Blocks: bus.Blocks{Text: &bus.Text{Markdown: "prune"},
			Commands: []bus.Command{{Command: "make x", Dir: "/w", Bind: "after:land"}}}})
	reply(rows.action, "done", "pruned")

	_, err := s.db.ExecContext(ctx, `UPDATE delivery SET conversation = 'answered', answered_at = 9 WHERE id IN (?, ?)`, rows.ask,
		rows.action)
	noErr(t, err)

	rows.open = put(&bus.Row{Channel: bus.ChannelNote, Recipient: AuthorUser, Sender: "keeper", Kind: bus.KindAction,
		Transport: bus.TransportDelivered, Blocks: bus.TextBlocks("later")})
	rows.comment = put(&bus.Row{Channel: bus.ChannelItem, Recipient: RoleSteward, Sender: AuthorUser, Blocks: bus.TextBlocks("note"),
		Transport: bus.TransportRead, Payload: `{"kind":"rewrote","refs":[3]}`})

	return rows
}

// A card holds every kind of delivery about its item with the user's answer: the class of #938, where a kind a reader
// left out dropped from the card's talk.
//

func TestCardTalkHasEveryDeliveryKind(t *testing.T) {
	t.Parallel()

	s := newStore(t)
	id := file(t, s, "talk")
	rows := talkAbout(t, s, id)

	card := boardCard(t, s, id)
	if card == nil {
		t.Fatal("no card")
	}

	if len(card.Asks) != 1 || card.Asks[0].ID != rows.ask || card.Asks[0].Step != 4 || card.Asks[0].AnswerKey != "A" ||
		card.Asks[0].AnswerText != "yes" || card.Asks[0].Answered == 0 {
		t.Errorf("asks %+v; want the answered question", card.Asks)
	}

	want := []Action{
		{ID: rows.action, At: 5, AnsweredAt: 9, Text: "prune", Command: "make x", Dir: "/w", Bind: "after:land", State: doneAction,
			Answer: "pruned"},
		{ID: rows.open, At: 5, Text: "later", State: openAction},
	}

	if len(card.Actions) != 2 || card.Actions[0] != want[0] || card.Actions[1] != want[1] {
		t.Errorf("actions %+v; want %+v", card.Actions, want)
	}

	if len(card.Comments) != 1 || card.Comments[0].ID != rows.comment || card.Comments[0].Kind != CmtRewrote ||
		len(card.Comments[0].Refs) != 1 || card.Comments[0].Refs[0] != 3 {
		t.Errorf("comments %+v; want the item's comment", card.Comments)
	}
}
