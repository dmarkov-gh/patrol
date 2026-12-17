package patrol

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/instruction"
	"patrol/internal/leader"
	"patrol/internal/session"
)

var errLaunch = errors.New("no workspace")

// fakeChat makes p open the chats name by name: each row runs once its hold passed, and the prompts are returned.
func fakeChat(t *testing.T, p *Patrol, names ...string) *[]string {
	t.Helper()

	prompts := &[]string{}

	p.newChat = func(ctx context.Context, _ session.ChatPick, prompt string, hold func(string) error) (string, error) {
		name := names[len(*prompts)]
		*prompts = append(*prompts, prompt)

		if err := hold(name); err != nil {
			return "", err
		}

		return name, p.sessions.Put(ctx, &session.Session{Name: name, Kind: session.KindChat, State: session.StateRunning})
	}

	return prompts
}

// foremanReads is what the deep pass of the foreman lists of the requests.
func foremanReads(t *testing.T, p *Patrol) string {
	t.Helper()

	var b strings.Builder

	noErr(t, p.briefRequests(t.Context(), &b))

	return b.String()
}

func TestForemanOffersTask(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()
	first, second := addFlagged(t, p, "reserve first", targetRequest, "a", "b"), addFlagged(t, p, "time out", targetRequest, "a")

	if got := foremanReads(t, p); !strings.Contains(got, "a:\n- #1") || !strings.Contains(got, "b:\n- #1") {
		t.Errorf("brief %q, want both requests by repo", got)
	}

	run := area.Run{Area: leader.Foreman, Kind: area.KindDeep, Output: area.Output{Tasks: []area.TaskOffer{
		{Title: "Safe uploads", Why: "one path", Requests: []int64{first, second}},
		{Title: "Again", Why: "held by now", Requests: []int64{second}},
	}}}

	o := p.carryOut(ctx, &run)
	if len(o.Actions) != 1 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "#2") {
		t.Fatalf("outcome %+v", o)
	}

	offer, err := p.instructions.OfferByID(ctx, 1)
	noErr(t, err)

	if offer.Title != "Safe uploads" || offer.Why != "one path" || len(offer.Requests) != 2 || offer.State != instruction.OfferOpen {
		t.Errorf("offer %+v", offer)
	}

	if got := foremanReads(t, p); got != "" {
		t.Errorf("the next deep pass reads %q while the offer is open", got)
	}

	noErr(t, p.DeclineOffer(ctx, 1, "not now"))

	for _, id := range []int64{first, second} {
		if x := wantState(t, p, id, instruction.StateOff); x.Rejected != "not now" {
			t.Errorf("declined request %+v", x)
		}
	}
}

func TestForemanListsAgedGuides(t *testing.T) {
	t.Parallel()

	p := instructionPatrol(t)
	guide := addFlagged(t, p, "tidy imports", targetGuide, "a")

	if got := foremanReads(t, p); got != "" {
		t.Errorf("brief %q lists a guide before its period", got)
	}

	p.cfg.GuideAfter = time.Nanosecond
	p.instructions.SetGuideAfter(time.Nanosecond)

	if got := foremanReads(t, p); !strings.Contains(got, "a:\n- #"+strconv.FormatInt(guide, 10)) {
		t.Errorf("brief %q, want the aged guide by repo", got)
	}

	_, err := p.instructions.Offer(t.Context(), leader.Foreman, "Tidy", "old", []int64{guide})
	noErr(t, err)

	if got := foremanReads(t, p); got != "" {
		t.Errorf("brief %q lists a guide an open offer holds", got)
	}
}

func TestStartOffer(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()
	detailed, err := p.instructions.Add(ctx, "reserve first", "steps", targetRequest, []string{"a"}, "user", false)
	noErr(t, err)

	plain := addFlagged(t, p, "time out", targetRequest, "a")
	id, err := p.instructions.Offer(ctx, leader.Foreman, "Safe uploads", "one path", []int64{detailed, plain})
	noErr(t, err)

	p.newChat = func(ctx context.Context, _ session.ChatPick, _ string, hold func(string) error) (string, error) {
		noErr(t, hold("chat-0"))
		noErr(t, p.sessions.Put(ctx, &session.Session{Name: "chat-0", Kind: session.KindChat, State: session.StateEnded}))

		return "chat-0", errLaunch
	}

	if err = p.StartOffer(ctx, id); !errors.Is(err, errLaunch) {
		t.Fatalf("a failed launch: %v", err)
	}

	if o, oerr := p.instructions.OfferByID(ctx, id); oerr != nil || o.State != instruction.OfferOpen {
		t.Errorf("after a failed launch the offer is %s, %v; want it open", o.State, oerr)
	}

	prompts := fakeChat(t, p, "chat-1", "chat-2")
	noErr(t, p.StartOffer(ctx, id))

	for _, want := range []string{"/task-new Safe uploads\n", "one path", "#1 (a): reserve first", "instruction show 1", "#2 (a): time out"} {
		if !strings.Contains((*prompts)[0], want) {
			t.Errorf("prompt %q lacks %q", (*prompts)[0], want)
		}
	}

	if !strings.HasPrefix((*prompts)[0], "/task-new ") || strings.Contains((*prompts)[0], "instruction show 2") {
		t.Errorf("prompt %q", (*prompts)[0])
	}

	if got := foremanReads(t, p); got != "" {
		t.Errorf("the deep pass reads %q while the chat runs", got)
	}

	noErr(t, p.sessions.Set(ctx, "chat-1", map[string]any{"state": session.StateEnded}))

	if got := foremanReads(t, p); !strings.Contains(got, "#1") || !strings.Contains(got, "#2") {
		t.Errorf("the deep pass reads %q after the chat closed with no task", got)
	}
}

// A kill between the launch and the answer leaves the offer open with its chat running.
func TestStartOfferAgain(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()
	request := addFlagged(t, p, "time out", targetRequest, "a")
	id, err := p.instructions.Offer(ctx, leader.Foreman, "Safe uploads", "one path", []int64{request})
	noErr(t, err)
	noErr(t, p.instructions.HoldOffer(ctx, id, "chat-1"))
	noErr(t, p.sessions.Put(ctx, &session.Session{Name: "chat-1", Kind: session.KindChat, State: session.StateRunning}))

	prompts := fakeChat(t, p, "chat-2", "chat-3")

	for _, label := range []string{"an open offer", "a started offer"} {
		// The row has no workspace to focus.
		if err = p.StartOffer(ctx, id); !errors.Is(err, session.ErrNotRunning) {
			t.Errorf("%s: %v, want the focus of chat-1 refused", label, err)
		}

		o, oerr := p.instructions.OfferByID(ctx, id)
		noErr(t, oerr)

		if len(*prompts) != 0 || o.State != instruction.OfferStarted || o.Session != "chat-1" {
			t.Errorf("%s: %d new chats, offer %+v; want it started in chat-1", label, len(*prompts), o)
		}
	}
}

func TestStartRequest(t *testing.T) {
	t.Parallel()

	p, ctx := instructionPatrol(t), t.Context()
	noErr(t, p.stepInstruct(ctx, "coder", leader.Foreman, targetRequest, []string{"a"}, "stub the client", ""))

	p.newChat = func(_ context.Context, _ session.ChatPick, _ string, hold func(string) error) (string, error) {
		noErr(t, hold("chat-0"))

		return "chat-0", errLaunch
	}

	if err := p.StartRequest(ctx, 1); !errors.Is(err, errLaunch) {
		t.Fatalf("a failed launch: %v", err)
	}

	if got := foremanReads(t, p); !strings.Contains(got, "#1 [on]") {
		t.Errorf("the deep pass reads %q after a failed launch, want #1 approved and free", got)
	}

	prompts := fakeChat(t, p, "chat-1", "chat-2")
	noErr(t, p.StartRequest(ctx, 1))

	if x := wantState(t, p, 1, instruction.StateOn); x.Marks[0].Chat != "chat-1" || !strings.HasPrefix((*prompts)[0], "/task-new stub") {
		t.Errorf("request %+v, prompt %q", x, (*prompts)[0])
	}

	guide := addFlagged(t, p, "a guide", targetGuide, "a")

	for _, id := range []int64{1, guide} {
		if err := p.StartRequest(ctx, id); !errors.Is(err, instruction.ErrNotFree) {
			t.Errorf("#%d started: %v, want refused", id, err)
		}
	}

	taken, err := p.instructions.TakeChat(ctx, "chat-1", "DEMO-1")
	if err != nil || !slices.Equal(taken, []int64{1}) {
		t.Errorf("taken %v, %v", taken, err)
	}
}
