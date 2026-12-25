package expert

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"patrol/internal/claude"
)

func TestCallerOf(t *testing.T) {
	t.Parallel()

	for name, want := range map[string]Caller{
		"item:12:architect:40": {Session: "item:12:architect:40", Agent: "architect", Item: 12, Step: 40},
		"item:12:reviewer:41":  {Session: "item:12:reviewer:41", Agent: "reviewer", Item: 12, Step: 41},
		"ABC-1":                {Session: "ABC-1", Task: "ABC-1"},
		"ABC-1:svc:api":        {Session: "ABC-1:svc:api", Task: "ABC-1"},
		"steward":              {Session: "steward"},
		"":                     {},
	} {
		got, err := CallerOf(name, 0)
		if err != nil || got != want {
			t.Errorf("%q: %+v %v", name, got, err)
		}
	}

	if c, err := CallerOf("steward", 9); err != nil || c.Item != 9 {
		t.Errorf("--issue on the steward: %+v %v", c, err)
	}

	if _, err := CallerOf("item:12:architect:40", 9); !errors.Is(err, ErrItem) {
		t.Errorf("another issue than the step's: %v", err)
	}

	if _, err := CallerOf("ask:sage:1", 0); !errors.Is(err, ErrNested) {
		t.Errorf("nested: %v", err)
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()

	experts := []string{Sage, "guard"}

	if err := (&Caller{Agent: "architect"}).Check("guard", experts); err != nil {
		t.Error(err)
	}

	if err := (&Caller{Agent: "sage"}).Check("sage", experts); !errors.Is(err, ErrSelf) {
		t.Errorf("self: %v", err)
	}

	if err := (&Caller{}).Check("coder", experts); !errors.Is(err, ErrAgent) {
		t.Errorf("a flow role: %v", err)
	}
}

func TestAnswerOfResult(t *testing.T) {
	t.Parallel()

	const body = `{"result":"answer","answer":"split the hook","issues":[{"kind":"bug","title":"Fix it","body":"a.go:1"}]}`

	for name, r := range map[string]*claude.Record{
		"structured": {Structured: json.RawMessage(body)},
		"fenced":     {Result: "```json\n" + body + "\n```"},
	} {
		c := &Call{}
		c.Fill(EndTimeout, 5, "fable", r, 1)

		if c.End != "" || c.Answer == nil || len(c.Answer.Issues) != 1 || c.Answer.Issues[0].Title != "Fix it" {
			t.Errorf("%s: %+v", name, c)
		}
	}

	for end, want := range map[string]string{"": EndNoAnswer, EndTokens: EndTokens} {
		c := &Call{}
		c.Fill(end, 5, "", nil, 1)

		if c.Answer != nil || c.End != want || !strings.Contains(c.Text(), "no answer: "+want) {
			t.Errorf("%q: %+v", end, c)
		}
	}
}

func TestExpertSchemaHasNoAskOff(t *testing.T) {
	t.Parallel()

	var s struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}

	if err := json.Unmarshal([]byte(Schema()), &s); err != nil {
		t.Fatal(err)
	}

	for key, want := range map[string]bool{"answer": true, "issues": true, "ask_off": false, "instructions": false} {
		if _, ok := s.Properties[key]; ok != want {
			t.Errorf("%s in %s: %t", key, Schema(), ok)
		}
	}
}

func TestPromptPrintsTheInstructionsBlock(t *testing.T) {
	t.Parallel()

	c := &Caller{Session: "KEY-1"}

	got := Prompt(c, "Your `notes.md`:\npins\n", "", "Instructions: ...\n- #1 [on] do it\n", "why?")
	for _, want := range []string{"pins", "- #1 [on] do it"} {
		if i := strings.Index(got, want); i < 0 || i > strings.Index(got, "Question:") {
			t.Errorf("%q in prompt %q", want, got)
		}
	}

	if got := Prompt(c, "", "", "", "why?"); strings.Contains(got, "Instructions") {
		t.Errorf("prompt without a block: %q", got)
	}
}

func TestCallEventActorIsTheCallerMember(t *testing.T) {
	t.Parallel()

	for session, want := range map[string]string{"item:3:architect:9": "architect", "K-1": "planner", "": "user", "deputy": "deputy"} {
		c := &Call{Agent: "sage", Caller: Caller{Session: session}, Question: "q"}
		if e := c.Event("ask:sage:1"); e.Actor != want || e.Session != "ask:sage:1" {
			t.Errorf("caller %q: actor %q session %q, want %q and the ask session", session, e.Actor, e.Session, want)
		}
	}

	if who := (&Caller{Session: "deputy"}).Who(); who != "the deputy" {
		t.Errorf("the deputy asks as %q", who)
	}
}

func TestCallerOfAnAreaRun(t *testing.T) {
	t.Parallel()

	c, err := CallerOf("area:keeper:3", 9)
	if err != nil || c.Agent != "keeper" || c.Item != 9 || c.Check("keeper", []string{"keeper"}) == nil {
		t.Errorf("an area run: %+v %v", c, err)
	}
}
