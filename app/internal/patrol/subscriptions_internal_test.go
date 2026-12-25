package patrol

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/bus"
	"patrol/internal/localfeatures"
)

// subAgents are the areas the subscription tests run as: a regular one and a leader.
var subAgents = []string{"keeper", area.Steward}

// wakeWord is the retired word for a subscription; `awake-mode` is a command name, not it.
var wakeWord = regexp.MustCompile(`(?i)\bwake`)

func inAnHour() string { return time.Now().Add(time.Hour).UTC().Format(time.RFC3339) }

// later is Runs with a clock two hours ahead, as the area sees it after a subscription's hour.
func later(p *Patrol) *area.Runs {
	return &area.Runs{DB: p.db, Now: func() time.Time { return time.Now().Add(2 * time.Hour) }}
}

func subRun(agent, kind string, out *area.Output) *area.Run {
	return &area.Run{ID: 1, Area: agent, Kind: kind, Output: *out}
}

func openSubscriptions(t *testing.T, p *Patrol, agent string) []bus.Subscription {
	t.Helper()

	list, err := p.areaRuns().Bus().SubscriptionsOf(t.Context(), agent)
	if err != nil {
		t.Fatal(err)
	}

	return list
}

func queuedTo(t *testing.T, p *Patrol, agent string) []area.Message {
	t.Helper()

	list, err := p.areaRuns().Messages(t.Context(), agent, 10, true)
	if err != nil {
		t.Fatal(err)
	}

	return list
}

func TestCarryOutStoresSubscription(t *testing.T) {
	t.Parallel()

	p := stewardPatrol(t)

	for _, agent := range subAgents {
		for _, kind := range []string{area.KindDeep, area.KindMessage} {
			out := area.Output{Subscribe: []area.SubscribeRequest{
				{Text: "read the log", At: inAnHour()},
				{Text: "bad", Delay: "soon", Kind: "item.state"},
			}}

			o := p.carryOut(t.Context(), subRun(agent, kind, &out))
			if len(o.Subscribe) != 1 || len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "subscribe 2") {
				t.Fatalf("%s %s outcome %+v", agent, kind, o)
			}
		}

		if list := openSubscriptions(t, p, agent); len(list) != 2 || list[0].Subscriber != agent || list[0].Text != "read the log" {
			t.Errorf("%s subscriptions %+v", agent, list)
		}
	}
}

func TestCarryOutStoresStandingSubscription(t *testing.T) {
	t.Parallel()

	p := stewardPatrol(t)
	out := area.Output{Subscribe: []area.SubscribeRequest{{Text: "settled", Kind: "item.state", Standing: true}}}

	if o := p.carryOut(t.Context(), subRun("keeper", area.KindDeep, &out)); len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	if list := openSubscriptions(t, p, "keeper"); len(list) != 1 || !list[0].Standing {
		t.Errorf("subscriptions %+v", list)
	}
}

func TestCarryOutRefusesUnpublishedKind(t *testing.T) {
	t.Parallel()

	p := stewardPatrol(t)
	p.cfg.LocalFeatures = []localfeatures.Row{localRow("dotfiles", true), localRow("idle", false)}
	out := area.Output{Subscribe: []area.SubscribeRequest{
		{Text: "never", Kind: "nothing.happened", Standing: true},
		{Text: "off", Kind: "idle.*", Standing: true},
		{Text: "local", Kind: "dotfiles.*", Standing: true},
	}}

	o := p.carryOut(t.Context(), subRun("keeper", area.KindDeep, &out))
	if len(o.Errors) != 2 || !strings.Contains(o.Errors[0], `"nothing.happened"`) || !strings.Contains(o.Errors[1], `"idle.*"`) {
		t.Fatalf("outcome %+v, want the unknown kind and the disabled local feature's refused", o)
	}

	if list := openSubscriptions(t, p, "keeper"); len(list) != 1 || list[0].Kind != "dotfiles.*" {
		t.Errorf("subscriptions %+v, want the enabled local feature's kind alone, though its set is not loaded", list)
	}
}

func TestSubscriptionDueStartsMessageRun(t *testing.T) {
	t.Parallel()

	p, ctx := areaPatrol(t), t.Context()
	out := area.Output{Subscribe: []area.SubscribeRequest{{Text: "read patrol.log for slow board builds", At: inAnHour()}}}

	if o := p.carryOut(ctx, subRun("keeper", area.KindDeep, &out)); len(o.Errors) != 0 {
		t.Fatalf("outcome %+v", o)
	}

	if err := p.areaRuns().Bus().Deliver(ctx); err != nil || len(queuedTo(t, p, "keeper")) != 0 {
		t.Fatalf("a subscription fired before its time: %v", err)
	}

	dueWakes(t, p)

	wantMessageRun(t, p, "read patrol.log for slow board builds")

	if _, err := p.db.ExecContext(ctx, `UPDATE delivery SET transport = 'delivered' WHERE cause_subscription > 0`); err != nil {
		t.Fatal(err)
	}

	if err := later(p).Bus().Deliver(ctx); err != nil {
		t.Fatal(err)
	}

	if list := openSubscriptions(t, p, "keeper"); len(list) != 0 {
		t.Errorf("a fired subscription stays open: %+v", list)
	}
}

// dueWakes makes every time subscription's wake row due, as its hour passing does.
func dueWakes(t *testing.T, p *Patrol) {
	t.Helper()

	if _, err := p.db.ExecContext(t.Context(), `UPDATE delivery SET not_before = 1 WHERE cause_subscription > 0`); err != nil {
		t.Fatal(err)
	}
}

// wantMessageRun checks the next run of the keeper is a message run on one message whose prompt holds text.
func wantMessageRun(t *testing.T, p *Patrol, text string) {
	t.Helper()

	kind, msgs, err := p.areaRunner().NextRun(t.Context(), &p.cfg.Areas[0])
	if err != nil || kind != area.KindMessage || len(msgs) != 1 {
		t.Fatalf("next %q %+v %v", kind, msgs, err)
	}

	prompt, err := p.areaBrief().Prompt(t.Context(), &p.cfg.Areas[0], &area.Run{ID: 2, Area: "keeper", Kind: kind}, msgs)
	if err != nil || !strings.Contains(prompt, text) {
		t.Fatalf("prompt:\n%s\n%v", prompt, err)
	}
}

// sayAgo queues a message to agent from author as if it came age ago.
func sayAgo(t *testing.T, p *Patrol, agent, author string, age time.Duration) {
	t.Helper()

	r := &area.Runs{DB: p.db, Now: func() time.Time { return time.Now().Add(-age) }}
	if _, err := r.Say(t.Context(), agent, author, "from "+author); err != nil {
		t.Fatal(err)
	}
}

func nextRunOf(t *testing.T, p *Patrol, agent string) (kind string, n int) {
	t.Helper()

	kind, msgs, err := p.areaRunner().NextRun(t.Context(), &area.Area{Agent: agent})
	if err != nil {
		t.Fatal(err)
	}

	return kind, len(msgs)
}

func TestNextAreaRunMechanicWaitsQuiet(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	sayAgo(t, p, agentMechanic, bus.SubAuthor, 2*time.Minute)

	if kind, n := nextRunOf(t, p, agentMechanic); kind != "" || n != 0 {
		t.Errorf("a 2m old subscription message started %q with %d messages, want to wait", kind, n)
	}

	p = areaPatrol(t)
	sayAgo(t, p, agentMechanic, bus.SubAuthor, 11*time.Minute)

	if kind, n := nextRunOf(t, p, agentMechanic); kind != area.KindMessage || n != 1 {
		t.Errorf("an 11m old subscription message started %q with %d messages, want a message run", kind, n)
	}
}

func TestNextAreaRunMechanicBatchMax(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)

	for _, age := range []time.Duration{35 * time.Minute, 20 * time.Minute, time.Minute} {
		sayAgo(t, p, agentMechanic, bus.SubAuthor, age)
	}

	if kind, n := nextRunOf(t, p, agentMechanic); kind != area.KindMessage || n != 3 {
		t.Errorf("next %q with %d messages, want one message run on all three", kind, n)
	}
}

func TestNextAreaRunMechanicPersonAtOnce(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	sayAgo(t, p, agentMechanic, bus.SubAuthor, time.Minute)
	sayAgo(t, p, agentMechanic, "user", time.Minute)

	if kind, n := nextRunOf(t, p, agentMechanic); kind != area.KindMessage || n != 2 {
		t.Errorf("next %q with %d messages, want a message run now", kind, n)
	}
}

func TestNextAreaRunOtherAgentNoWait(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	sayAgo(t, p, "keeper", bus.SubAuthor, time.Minute)

	if kind, n := nextRunOf(t, p, "keeper"); kind != area.KindMessage || n != 1 {
		t.Errorf("next %q with %d messages, want a message run now", kind, n)
	}
}

func TestUnsubscribeClosesOwnOnly(t *testing.T) {
	t.Parallel()

	p := stewardPatrol(t)

	for _, agent := range subAgents {
		out := area.Output{Subscribe: []area.SubscribeRequest{{Text: "check " + agent, At: inAnHour()}}}
		p.carryOut(t.Context(), subRun(agent, area.KindDeep, &out))
	}

	out := area.Output{Unsubscribe: []int64{openSubscriptions(t, p, "keeper")[0].ID, openSubscriptions(t, p, area.Steward)[0].ID}}

	o := p.carryOut(t.Context(), subRun("keeper", area.KindMessage, &out))
	if len(o.Errors) != 1 || !strings.Contains(o.Errors[0], "unsubscribe") {
		t.Fatalf("outcome %+v", o)
	}

	dueWakes(t, p)

	if err := later(p).Bus().Deliver(t.Context()); err != nil {
		t.Fatal(err)
	}

	if len(openSubscriptions(t, p, "keeper")) != 0 || len(queuedTo(t, p, "keeper")) != 0 {
		t.Error("a closed subscription stays open or fired")
	}

	if len(queuedTo(t, p, area.Steward)) != 1 {
		t.Error("the other area's subscription was closed")
	}
}

// wantPrompts checks the prompt of every run kind of agent against contain.
func wantPrompts(t *testing.T, p *Patrol, agent string, contain func(prompt string) bool) {
	t.Helper()

	a, _ := p.cfg.Areas.Get(agent)
	msgs := []area.Message{{ID: 1, Author: "user", Body: "hi"}}

	for _, kind := range []string{area.KindDeep, area.KindCall, area.KindMessage} {
		if agent == area.Steward && kind == area.KindCall {
			continue
		}

		prompt, err := p.areaBrief().Prompt(t.Context(), &a, &area.Run{ID: 1, Area: agent, Kind: kind}, msgs)
		if err != nil || !contain(prompt) {
			t.Fatalf("%s %s prompt:\n%s\n%v", agent, kind, prompt, err)
		}
	}
}

func TestAreaPromptListsSubscriptions(t *testing.T) {
	t.Parallel()

	p := stewardPatrol(t)

	for _, agent := range subAgents {
		wantPrompts(t, p, agent, func(s string) bool {
			return strings.Contains(s, "Your open subscriptions: none") && strings.Contains(s, "`unsubscribe`") &&
				strings.Contains(s, "`standing: true`") && !wakeWord.MatchString(s)
		})

		out := area.Output{Subscribe: []area.SubscribeRequest{{Text: "look again", Kind: "item.state", Item: 7, Delay: "24h", Standing: true}}}
		p.carryOut(t.Context(), subRun(agent, area.KindDeep, &out))

		line := areabrief.SubscriptionLine(&bus.Subscription{ID: openSubscriptions(t, p, agent)[0].ID, Kind: "item.state", Item: 7,
			Delay: 24 * time.Hour, Standing: true, Text: "look again"})

		wantPrompts(t, p, agent, func(s string) bool {
			return strings.Contains(s, "- "+line+"\n") && !wakeWord.MatchString(s)
		})
	}
}

func TestNoSubscriptionsArea(t *testing.T) {
	t.Parallel()

	p := stewardPatrol(t)

	for i := range p.cfg.Areas {
		p.cfg.Areas[i].NoSubscriptions = true
	}

	for _, agent := range subAgents {
		wantPrompts(t, p, agent, func(s string) bool {
			return !strings.Contains(s, "`subscribe`") && !strings.Contains(s, "Your open subscriptions")
		})

		out := area.Output{Subscribe: []area.SubscribeRequest{{Text: "x", At: inAnHour()}}, Unsubscribe: []int64{1}}

		o := p.carryOut(t.Context(), subRun(agent, area.KindMessage, &out))
		if len(o.Errors) != 2 || len(o.Subscribe) != 0 || len(openSubscriptions(t, p, agent)) != 0 {
			t.Errorf("%s outcome %+v", agent, o)
		}
	}
}

func TestNextAreaRunStewardBatchesPatrolNotes(t *testing.T) {
	t.Parallel()

	p := areaPatrol(t)
	sayAgo(t, p, area.Steward, patrolName, time.Minute)
	sayAgo(t, p, area.Steward, patrolName, 2*time.Minute)

	if kind, n := nextRunOf(t, p, area.Steward); kind != "" || n != 0 {
		t.Errorf("fresh patrol notes started %q with %d messages, want to wait", kind, n)
	}

	r := &area.Runs{DB: p.db, Now: time.Now}
	if _, err := r.Say(t.Context(), area.Steward, patrolName, "#7 needs you: user comment"); err != nil {
		t.Fatal(err)
	}

	if kind, n := nextRunOf(t, p, area.Steward); kind != area.KindMessage || n != 3 {
		t.Errorf("next %q with %d messages, want one run on all three", kind, n)
	}

	checkNeedsYouShortensTheWindow(t, areaPatrol(t))
}

func checkNeedsYouShortensTheWindow(t *testing.T, p *Patrol) {
	t.Helper()

	sayAgo(t, p, area.Steward, patrolName, DefaultTuning().NeedsMax+time.Minute)
	sayAgo(t, p, area.Steward, patrolName, time.Minute)

	if kind, n := nextRunOf(t, p, area.Steward); kind != "" || n != 0 {
		t.Errorf("notes past DefaultTuning().NeedsMax started %q with %d messages, want to wait", kind, n)
	}

	r := &area.Runs{DB: p.db, Now: time.Now}
	if _, err := r.Say(t.Context(), area.Steward, patrolName, "#7 needs you: x"); err != nil {
		t.Fatal(err)
	}

	if kind, n := nextRunOf(t, p, area.Steward); kind != area.KindMessage || n != 3 {
		t.Errorf("next %q with %d messages, want one run on all three", kind, n)
	}
}
