package boardhealth

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"patrol/internal/engine"
	"patrol/internal/flow"
	"patrol/internal/leader"
	"patrol/internal/tracker"
)

// The rules' names.
const (
	RuleNeedsYou  = "needs-you-again"
	RuleSameInput = "same-input"
	RuleRetried   = "retried-twice"
	RuleAllWait   = "all-wait"
	RuleIdle      = "nothing-runs"
	RuleFigures   = "figures"
)

const (
	times     = 2                // a repeat at this count is a finding
	idleLimit = 30 * time.Minute // of idling with patrol awake
	wholeSelf = "board"          // the subject of a finding about the whole board
)

type (
	Rule struct {
		Name      string
		Threshold string
		check     func(*Board) []Finding
	}

	// Finding is one thing wrong on a board. Subject names it and stays the same while it stands; Item is 0 for none.
	Finding struct {
		Rule, Subject, Text string
		Item                int64
		Since               int64
	}
)

// Rules are the checks of a board.
func Rules() []Rule {
	idle := fmt.Sprintf("%d minutes", int(idleLimit.Minutes()))

	return []Rule{
		{RuleNeedsYou, fmt.Sprintf("%d equal reasons on an item", times), needsYouAgain},
		{RuleSameInput, "2 rounds in a row on one tree and brief", sameInput},
		{RuleRetried, fmt.Sprintf("%d retries of a failed step", times), retriedTwice},
		{RuleAllWait, idle, allWait},
		{RuleIdle, idle, nothingRuns},
		{RuleFigures, fmt.Sprintf("%.1f× the median of the weeks before and above each", overUsual), offFigures},
	}
}

// Text is the message that hands the findings to the leader.
func Text(who string, found []Finding) string {
	var b strings.Builder

	fmt.Fprintf(&b, "Health of the %s's board, new findings:\n", who)

	for k := range found {
		fmt.Fprintf(&b, "- %s: %s\n", found[k].Rule, found[k].Text)
	}

	b.WriteString("Fix the board first: retry the step, set or drop a dep, or send the item a message. " +
		"File an issue only when the cause is in patrol itself.")

	return b.String()
}

func (f *Finding) same(o Finding) bool { return f.Rule == o.Rule && f.Subject == o.Subject }

func (b *Board) check() []Finding {
	var out []Finding

	for _, r := range Rules() {
		for _, f := range r.check(b) {
			f.Rule = r.Name
			out = append(out, f)
		}
	}

	return out
}

func needsYouAgain(b *Board) []Finding {
	return repeated(b.problems, func(r *repeat) string {
		return fmt.Sprintf("#%d needed you %d times since %s: %s", r.item, r.n, clock(r.since), clip(strings.TrimPrefix(r.what, needsYou)))
	})
}

func retriedTwice(b *Board) []Finding {
	return repeated(b.retries, func(r *repeat) string {
		return fmt.Sprintf("#%d: the %s step was retried %d times since %s", r.item, r.what, r.n, clock(r.since))
	})
}

func repeated(list []repeat, text func(*repeat) string) []Finding {
	var out []Finding

	for k := range list {
		if r := &list[k]; r.n >= times {
			out = append(out, Finding{Subject: fmt.Sprintf("#%d %s", r.item, r.what), Text: text(r), Item: r.item, Since: r.since})
		}
	}

	return out
}

// sameInput finds a step whose two newest rounds started from one tree and one brief.
func sameInput(b *Board) []Finding {
	var out []Finding

	for k := range b.rounds {
		r := &b.rounds[k]
		if k == 0 || k+1 < len(b.rounds) && b.rounds[k+1].item == r.item && b.rounds[k+1].step == r.step {
			continue
		}

		p := &b.rounds[k-1]
		if p.item != r.item || p.step != r.step || r.tree == "" || r.brief == "" || p.tree != r.tree || p.brief != r.brief {
			continue
		}

		out = append(out, Finding{Subject: fmt.Sprintf("#%d %s", r.item, r.step), Item: r.item, Since: p.started,
			Text: fmt.Sprintf("#%d: rounds %d and %d of the %s step ran on the same tree and brief, the first at %s",
				r.item, p.round, r.round, r.step, clock(p.started))})
	}

	return out
}

// quiet says the board runs nothing though its intake is on and nothing outside the board holds it.
func (b *Board) quiet() bool { return b.on && b.state.Ready && !b.state.Limited && !b.running }

// idledSince says patrol ran jobs for idleLimit since at; a sleep of the Mac does not count.
func (b *Board) idledSince(at int64) bool {
	n := 0

	for _, beat := range b.beats {
		if beat >= at {
			n++
		}
	}

	return n*beatSpan >= int(idleLimit.Seconds())
}

// allWait finds a board on which each item in work or held after groom waits for the user's answer.
func allWait(b *Board) []Finding {
	if !b.quiet() {
		return nil
	}

	var (
		lines []string
		since = b.idle
	)

	for k := range b.items {
		i := &b.items[k]
		_, bar := b.blocked(i)

		switch {
		case bar != "":
			continue
		case b.takeable(i):
			return nil
		case i.Run == tracker.RunStop || !i.begun():
			continue
		case len(i.asks) == 0:
			return nil
		}

		first := i.asks[0].at
		for _, a := range i.asks {
			first = min(first, a.at)
			lines = append(lines, fmt.Sprintf("%s, since %s: %s", i.name(), clock(a.at), a.text))
		}

		since = max(since, first)
	}

	if len(lines) == 0 || !b.idledSince(since) {
		return nil
	}

	return []Finding{{Subject: wholeSelf, Since: since,
		Text: fmt.Sprintf("no step runs since %s, all work waits for the user's answer:\n  %s", clock(since), strings.Join(lines, "\n  "))}}
}

// nothingRuns finds a board that starts nothing though it has work, for a reason that does not end by itself.
func nothingRuns(b *Board) []Finding {
	if !b.quiet() || len(allWait(b)) > 0 {
		return nil
	}

	var (
		lines []string
		since int64
	)

	for k := range b.items {
		i := &b.items[k]

		why := b.idleWhy(i)
		if why == "" {
			continue
		}

		if len(lines) == 0 || i.Updated < since {
			since = i.Updated
		}

		lines = append(lines, i.name()+": "+why)
	}

	since = max(since, b.idle)
	if len(lines) == 0 || !b.idledSince(since) {
		return nil
	}

	return []Finding{{Subject: wholeSelf, Since: since,
		Text: fmt.Sprintf("the intake is on and no step runs since %s, but there is work:\n  %s", clock(since), strings.Join(lines, "\n  "))}}
}

func (i *boardItem) name() string { return fmt.Sprintf("#%d %s", i.ID, clip(i.Title)) }

// begun says the item is in work, held after groom or waiting for the user's action, and awaits nothing outside patrol.
func (i *boardItem) begun() bool {
	return !i.awaits && (engine.InWork(&i.Item) || i.GroomHold() != nil || i.needsAction())
}

func (i *boardItem) needsAction() bool {
	return i.State == tracker.StateWaiting && i.Waiting.Reason == tracker.WaitUserAction
}

// goesOn says the item's wait ends without the leader or the user.
func (i *boardItem) goesOn() bool {
	return i.awaits || flow.KnownWait(tracker.WaitReason(&i.Item, i.decided))
}

// takeable says the leader's intake may start the item now.
func (b *Board) takeable(i *boardItem) bool {
	_, bar := b.blocked(i)

	return bar == "" && b.wanted(i)
}

// blocked names what bars the item's take, in the intake's order, and the issue that holds it, 0 for full slots; why is
// "" for an item nothing bars or that waits for no take.
func (b *Board) blocked(i *boardItem) (holder int64, why string) {
	waiter := engine.SlotWaiter(&i.Item) && i.Run != tracker.RunStop
	groomed := i.State == tracker.StateGroomed && b.wanted(i)

	if (waiter || groomed) && !slices.Contains(b.exempt, i.ID) {
		if len(b.breakage) > 0 {
			holder = b.holderOf(b.breakage)

			return holder, fmt.Sprintf("the open breakage #%d holds the takes", holder)
		}

		if groomed && len(b.mainFix) > 0 {
			holder = b.holderOf(b.mainFix)

			return holder, fmt.Sprintf("main is red: its fix #%d is open", holder)
		}
	}

	if (groomed || b.kind == tracker.KindReview && b.wanted(i)) && b.state.Slots > 0 && b.busy() >= b.state.Slots {
		return 0, "the slots are full"
	}

	return 0, ""
}

// holderOf is the first of ids whose wait ends by itself, else the first.
func (b *Board) holderOf(ids []int64) int64 {
	for _, id := range ids {
		if b.byID(id).goesOn() {
			return id
		}
	}

	return ids[0]
}

func (b *Board) byID(id int64) *boardItem {
	return &b.items[slices.IndexFunc(b.items, func(i boardItem) bool { return i.ID == id })]
}

// busy counts the items that hold a slot against a take; on a quiet board no part does, as only a running step holds one.
func (b *Board) busy() int {
	n := 0

	for k := range b.items {
		s := b.items[k].State
		if b.kind != tracker.KindPart && s == tracker.StateWorking || b.kind == tracker.KindReview && s == tracker.StateAsking {
			n++
		}
	}

	return n
}

// wanted says the item waits for the intake to start it.
func (b *Board) wanted(i *boardItem) bool {
	if i.Run == tracker.RunStop || i.held {
		return false
	}

	if i.State == tracker.StateGroomed {
		return i.GroomHold() == nil
	}

	if i.State != tracker.StateNew {
		return false
	}

	switch b.kind {
	case tracker.KindPart:
		return i.spec
	case tracker.KindReview:
		_, ok := leader.Match(b.state.Rules, i.Extra.Author, i.Repo)

		return ok && !i.Extra.WaitsOnMR()
	case tracker.KindIssue:
	}

	return true
}

// idleWhy is what patrol knows of why the item has no step; "" for one that needs none, waits for the user or goes on by
// itself, and for one full slots bar, whose holders say why.
func (b *Board) idleWhy(i *boardItem) string {
	holder, bar := b.blocked(i)

	switch {
	case holder != 0 && !b.byID(holder).goesOn():
		return bar
	case bar != "" || !b.wanted(i) && (!i.begun() || len(i.asks) > 0) || i.goesOn():
		return ""
	}

	return cmp.Or(tracker.WaitReason(&i.Item, i.decided), "patrol stored no reason")
}

func offFigures(b *Board) []Finding {
	var out []Finding

	for k := range b.figures {
		w := &b.figures[k]

		usual, off := w.off()
		if !off {
			continue
		}

		out = append(out, Finding{Subject: w.name, Since: b.now.Unix(),
			Text: fmt.Sprintf("%s is %s over the last %d days, usually %s", w.what, w.unit(w.weeks[0].value(w.total)), weekDays, w.unit(usual))})
	}

	slices.SortFunc(out, func(x, y Finding) int { return cmp.Compare(x.Subject, y.Subject) })

	return out
}
