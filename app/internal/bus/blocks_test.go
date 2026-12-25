package bus_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"patrol/internal/bus"
)

func fullBlocks() bus.Blocks {
	return bus.Blocks{
		Text: &bus.Text{Markdown: "hello **x**"},
		Question: &bus.QuestionBlock{Text: "Ship?", Required: true, Free: true, Options: []bus.Option{
			{Key: "a", Label: "Yes", Action: "ship", Shot: 3, Pick: []string{"bob"}, Switch: true, On: true, Required: true},
			{Key: "b", Label: "No"},
		}},
		Answer:   &bus.Answer{Option: "a", Text: "go"},
		Refs:     []bus.Ref{{Kind: "item", ID: "7"}, {Kind: "mr", ID: "12"}},
		Facts:    bus.Facts{"b": "2", "a": "1"},
		Commands: []bus.Command{{Command: "make test", Dir: "/w", Bind: "before:ship"}},
		Meta:     &bus.Meta{At: 5, Model: "opus", Tokens: 100, Minutes: 1.5, Branch: "br", Files: []string{"f"}},
	}
}

var fileRef = bus.Ref{Kind: bus.RefFile, ID: "1-a.png", Name: "a.png", Media: bus.UploadImage}

func roundTrip[T any](t *testing.T, name string, v T) {
	t.Helper()

	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}

	var got T
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%s: %v", name, err)
	}

	if !reflect.DeepEqual(v, got) {
		t.Errorf("%s: got %+v, want %+v", name, got, v)
	}
}

func TestBlocksRoundTrip(t *testing.T) {
	t.Parallel()

	b := fullBlocks()
	roundTrip(t, "text", *b.Text)
	roundTrip(t, "question", *b.Question)
	roundTrip(t, "answer", *b.Answer)
	roundTrip(t, "ref", b.Refs[0])
	roundTrip(t, "file ref", fileRef)
	roundTrip(t, "facts", b.Facts)
	roundTrip(t, "command", b.Commands[0])
	roundTrip(t, "meta", *b.Meta)
	roundTrip(t, "blocks", b)
}

func TestBlocksValidate(t *testing.T) {
	t.Parallel()

	opts := func(o ...bus.Option) *bus.QuestionBlock { return &bus.QuestionBlock{Text: "q", Options: o} }
	cmd := func(bind string) []bus.Command { return []bus.Command{{Command: "ls", Bind: bind}} }
	cases := []struct {
		name string
		b    bus.Blocks
		ok   bool
	}{
		{"full from patrol", fullBlocks(), true},
		{"empty", bus.Blocks{}, false},
		{"text ok", bus.Blocks{Text: &bus.Text{Markdown: "x"}}, true},
		{"file ref", bus.Blocks{Refs: []bus.Ref{fileRef}}, true},
		{"text blank", bus.Blocks{Text: &bus.Text{Markdown: " "}}, false},
		{"question ok", bus.Blocks{Question: opts(bus.Option{Key: "a", Label: "A"})}, true},
		{"question no text", bus.Blocks{Question: &bus.QuestionBlock{}}, false},
		{"option no key", bus.Blocks{Question: opts(bus.Option{Label: "A"})}, false},
		{"option no label", bus.Blocks{Question: opts(bus.Option{Key: "a"})}, false},
		{"duplicate keys", bus.Blocks{Question: opts(bus.Option{Key: "a", Label: "A"}, bus.Option{Key: "a", Label: "B"})}, false},
		{"pick ok", bus.Blocks{Question: &bus.QuestionBlock{Text: "q", Pick: "a", Options: []bus.Option{{Key: "a", Label: "A"}}}}, true},
		{"pick off the options", bus.Blocks{Question: &bus.QuestionBlock{Text: "q", Pick: "b",
			Options: []bus.Option{{Key: "a", Label: "A"}}}}, false},
		{"answer option", bus.Blocks{Answer: &bus.Answer{Option: "a"}}, true},
		{"answer text", bus.Blocks{Answer: &bus.Answer{Text: "t"}}, true},
		{"answer none", bus.Blocks{Answer: &bus.Answer{}}, false},
		{"ref ok", bus.Blocks{Refs: []bus.Ref{{Kind: "commit", ID: "abc"}}}, true},
		{"ref bad kind", bus.Blocks{Refs: []bus.Ref{{Kind: "x", ID: "1"}}}, false},
		{"ref no id", bus.Blocks{Refs: []bus.Ref{{Kind: "run"}}}, false},
		{"facts ok", bus.Blocks{Facts: bus.Facts{"k": "v"}}, true},
		{"facts empty key", bus.Blocks{Facts: bus.Facts{"": "v"}}, false},
		{"command ok", bus.Blocks{Commands: cmd("after:land")}, true},
		{"command reload", bus.Blocks{Commands: cmd("after:reload")}, true},
		{"command unbound", bus.Blocks{Commands: cmd("")}, true},
		{"command empty", bus.Blocks{Commands: []bus.Command{{}}}, false},
		{"bind bad", bus.Blocks{Commands: cmd("now")}, false},
		{"bind before empty", bus.Blocks{Commands: cmd("before:")}, false},
		{"meta negative", bus.Blocks{Meta: &bus.Meta{Tokens: -1}}, false},
	}

	for _, c := range cases {
		err := c.b.Validate(true)
		if (err == nil) != c.ok {
			t.Errorf("%s: err=%v, want ok=%v", c.name, err, c.ok)
		}
	}

	if err := fullBlocks().Validate(false); err == nil {
		t.Error("meta from a non-patrol writer accepted")
	}

	b := fullBlocks()
	b.Meta = nil

	if err := b.Validate(false); err != nil {
		t.Errorf("full without meta: %v", err)
	}
}

func TestBlocksPlain(t *testing.T) {
	t.Parallel()

	b := fullBlocks()
	checks := map[string]struct{ got, want string }{
		"text":     {b.Text.Plain(), "hello **x**"},
		"question": {b.Question.Plain(), "Ship?\na) Yes\nb) No"},
		"answer":   {b.Answer.Plain(), "a: go"},
		"answer o": {bus.Answer{Option: "a"}.Plain(), "a"},
		"answer t": {bus.Answer{Text: "go"}.Plain(), "go"},
		"ref":      {b.Refs[0].Plain(), "item 7"},
		"facts":    {b.Facts.Plain(), "a: 1\nb: 2"},
		"command":  {b.Commands[0].Plain(), "make test (in /w)"},
		"command2": {bus.Command{Command: "ls"}.Plain(), "ls"},
		"meta":     {b.Meta.Plain(), "opus, 100 tokens, 1.5 min, br"},
		"blocks":   {b.Plain(), "hello **x**\n\nShip?\na) Yes\nb) No\n\na: go\n\nitem 7\nmr 12\n\na: 1\nb: 2\n\nmake test (in /w)"},
	}

	for name, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: got %q, want %q", name, c.got, c.want)
		}
	}

	if (bus.Blocks{}).Plain() != "" {
		t.Error("empty Blocks has plain text")
	}
}

func TestQuestionCheck(t *testing.T) {
	t.Parallel()

	opts := []bus.Option{{Key: "a", Label: "Yes"}, {Key: "b", Label: "Say why", Action: bus.ActionReply}}
	closed := bus.QuestionBlock{Text: "Ship?", Options: opts, Required: true}
	free := bus.QuestionBlock{Text: "Ship?", Options: opts, Free: true}

	for _, c := range []struct {
		name string
		q    bus.QuestionBlock
		a    bus.Answer
		ok   bool
	}{
		{"known key", closed, bus.Answer{Option: "a"}, true},
		{"reply option with text", closed, bus.Answer{Option: "b", Text: "later"}, true},
		{"unknown key", closed, bus.Answer{Option: "z"}, false},
		{"reply option without text", closed, bus.Answer{Option: "b"}, false},
		{"reply option with blank text", closed, bus.Answer{Option: "b", Text: "  "}, false},
		{"text only on a closed question", closed, bus.Answer{Text: "hm"}, false},
		{"empty answer", free, bus.Answer{}, false},
		{"text only on a free question", free, bus.Answer{Text: "hm"}, true},
		{"unknown key on a free question", free, bus.Answer{Option: "z", Text: "hm"}, false},
	} {
		err := c.q.Check(c.a)
		if c.ok && err != nil {
			t.Errorf("%s: %v", c.name, err)
		}

		if !c.ok && !errors.Is(err, bus.ErrBlock) {
			t.Errorf("%s: %v, want ErrBlock", c.name, err)
		}
	}
}
