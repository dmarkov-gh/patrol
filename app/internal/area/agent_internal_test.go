package area

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/bus"
)

type replyEntry struct {
	Properties map[string]any `json:"properties"`
}

func schemaReply(t *testing.T) replyEntry {
	t.Helper()

	var got struct {
		Properties struct {
			Replies struct {
				Entry replyEntry `json:"additionalProperties"` //nolint:tagliatelle // JSON Schema key
			} `json:"replies"`
		} `json:"properties"`
	}

	if err := json.Unmarshal([]byte(Schema("keeper", outputsOf("keeper"), testTargets)), &got); err != nil {
		t.Fatal(err)
	}

	return got.Properties.Replies.Entry
}

// takenRun is guard's message run on a new row of each of rows, with their ids.
func takenRun(t *testing.T, r *Runs, rows ...bus.Row) (run Run, ids []int64) {
	t.Helper()

	ids = make([]int64, len(rows))

	for i := range rows {
		row := rows[i]
		row.At, row.Channel, row.Recipient = 1, bus.ChannelRun, "guard"

		if row.Blocks.Text == nil && row.Blocks.Question == nil {
			row.Blocks = bus.TextBlocks("gate")
		}

		id, err := bus.Insert(t.Context(), r.DB, &row)
		if err != nil {
			t.Fatal(err)
		}

		ids[i] = id
	}

	run, err := r.Start(t.Context(), "guard", KindMessage, "", ids)
	if err != nil {
		t.Fatal(err)
	}

	return run, ids
}

// unfitIDs are the messages Unanswered names when the run's output holds replies.
func unfitIDs(t *testing.T, r *Runs, run *Run, replies map[string]Reply) []int64 {
	t.Helper()

	run.Output.Replies = replies

	list, err := r.Unanswered(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}

	ids := make([]int64, 0, len(list))

	for i := range list {
		if list[i].Why == nil {
			t.Errorf("message %d is unfit without a reason", list[i].Message.ID)
		}

		ids = append(ids, list[i].Message.ID)
	}

	return ids
}

func TestSchemaQuestionOptionEnum(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	options := []bus.Option{{Key: "a", Label: "A"}, {Key: "b", Label: "B"}}
	asked := bus.Row{Sender: "user", Expects: bus.ExpectsAnswer,
		Blocks: bus.Blocks{Question: &bus.QuestionBlock{Text: "which?", Options: options}}}
	run, ids := takenRun(t, r, asked, bus.Row{Sender: "user", Expects: bus.ExpectsAnswer})
	question, plain := ids[0], ids[1]

	pick := func(option string) Reply {
		return Reply{Verdict: bus.VerdictAnswered, Answer: &bus.Answer{Option: option}}
	}
	fine := Reply{Verdict: bus.VerdictAnswered, Text: "fine"}

	for name, tc := range map[string]struct {
		question, plain Reply
		want            []int64
	}{
		"fitting, option without text": {pick("a"), fine, nil},
		"fitting, answer text":         {pick("b"), Reply{Verdict: bus.VerdictRefused, Answer: &bus.Answer{Text: "no"}}, nil},
		"missing option":               {fine, fine, []int64{question}},
		"unknown option":               {pick("c"), fine, []int64{question}},
		"option without a question": {pick("a"),
			Reply{Verdict: bus.VerdictAnswered, Text: "fine", Answer: &bus.Answer{Option: "a"}}, []int64{plain}},
		"unknown verdict": {pick("a"), Reply{Verdict: "maybe", Text: "fine"}, []int64{plain}},
		"blank text":      {pick("a"), Reply{Verdict: bus.VerdictClosed, Text: " "}, []int64{plain}},
	} {
		got := unfitIDs(t, r, &run, map[string]Reply{key(question): tc.question, key(plain): tc.plain})
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: unfit %v, want %v", name, got, tc.want)
		}
	}

	if got := unfitIDs(t, r, &run, nil); !slices.Equal(got, ids) {
		t.Errorf("no replies: unfit %v, want %v", got, ids)
	}
}

func TestSchemaAckReadOnly(t *testing.T) {
	t.Parallel()

	r := areaRuns(t)
	run, ids := takenRun(t, r,
		bus.Row{Sender: bus.SubscriberPatrol, Expects: bus.ExpectsAck},
		bus.Row{Sender: "user", Expects: bus.ExpectsAnswer},
		bus.Row{Sender: "user", Expects: bus.ExpectsNone},
		bus.Row{Sender: "keeper", Expects: bus.ExpectsAck, Kind: bus.KindReply, ReplyTo: 9})
	ack, asked := ids[0], ids[1]

	read, answered := Reply{Verdict: bus.VerdictRead}, Reply{Verdict: bus.VerdictAnswered, Text: "fine"}

	if got := unfitIDs(t, r, &run, map[string]Reply{key(ack): read, key(asked): answered}); len(got) != 0 {
		t.Errorf("fitting replies are unfit: %v", got)
	}

	if got := unfitIDs(t, r, &run, map[string]Reply{key(ack): answered, key(asked): read}); !slices.Equal(got, []int64{ack, asked}) {
		t.Errorf("unfit %v, want the ack %d and the message %d", got, ack, asked)
	}
}

func TestAuthFailed(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		log  string
		want bool
	}{
		"auth":   {`{"type":"result","result":"Invalid API key · Please run /login"}`, true},
		"plain":  {`{"type":"system"}`, false},
		"empty":  {"", false},
		"absent": {"-", false},
	} {
		path := filepath.Join(t.TempDir(), "log")
		if tc.log != "-" {
			if err := os.WriteFile(path, []byte(tc.log), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		if got := AuthFailed(path); got != tc.want {
			t.Errorf("%s: AuthFailed = %v, want %v", name, got, tc.want)
		}
	}
}

func TestSchemaFactsOpen(t *testing.T) {
	t.Parallel()

	facts, _ := schemaReply(t).Properties["facts"].(map[string]any)
	extra, _ := facts["additionalProperties"].(map[string]any)

	if facts["type"] != "object" || extra["type"] != "string" {
		t.Errorf("facts %v; want an object of strings", facts)
	}
}
