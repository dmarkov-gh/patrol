package areabrief

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"patrol/internal/area"
	"patrol/internal/bus"
	"patrol/internal/tracker"
)

// briefTriage is what a run handed new issues reads beside its messages: each new issue's card, the groomed ones
// whose level the run may set, and the board of open issues. Nothing without a triage message.
func (p *Brief) briefTriage(ctx context.Context, b *strings.Builder, msgs []area.Message) error {
	var fresh []int64

	for i := range msgs {
		if id, ok := bus.TriageItem(msgs[i].Body); ok {
			fresh = append(fresh, id)
		}
	}

	if len(fresh) == 0 {
		return nil
	}

	last, err := p.Tracker().LastTriage(ctx)
	if err != nil {
		return err
	}

	groomed, err := p.Tracker().GroomedSince(ctx, last)
	if err != nil {
		return err
	}

	b.WriteString("\nFollow your Triage section for each `Triage #ID` message: answer each new issue below in `triage`, " +
		"its id in `issue`; one you leave out is triaged again. For each groomed issue below, set or revise its level by " +
		"your level rules and its groom in `levels` (issue, level, why); leave out one whose level stays. The message needs " +
		"no reply.\n")

	for _, part := range []struct {
		head string
		ids  []int64
	}{{"New issue", fresh}, {"Groomed issue", groomed}} {
		for _, id := range part.ids {
			text, cerr := p.issueCard(ctx, id)
			if cerr != nil {
				return cerr
			}

			fmt.Fprintf(b, "\n## %s #%d\n%s\n", part.head, id, text)
		}
	}

	return p.briefTriageBoard(ctx, b)
}

// issueCard is the issue's card as the steward reads it, with its level.
func (p *Brief) issueCard(ctx context.Context, id int64) (string, error) {
	i, err := p.Tracker().Get(ctx, id)
	if err != nil {
		return "", err
	}

	card, err := p.Tracker().Brief(ctx, id, tracker.RoleSteward)
	if err != nil {
		return "", err
	}

	if i.Level != "" {
		card = fmt.Sprintf("Its level is %s, set by %s.\n%s", i.Level, i.LevelBy, card)
	}

	return card, nil
}

// briefTriageBoard is every open issue as one line: id, state, level, size, deps and title.
func (p *Brief) briefTriageBoard(ctx context.Context, b *strings.Builder) error {
	list, err := p.Tracker().List(ctx, tracker.Filter{Kinds: []tracker.Kind{tracker.KindIssue}, States: tracker.OpenStates()})
	if err != nil {
		return err
	}

	b.WriteString("\n## Board: every open issue\n")

	for k := range list {
		i := &list[k]

		fmt.Fprintf(b, "- #%d [%s] %s", i.ID, i.State, cmp.Or(i.Level, "default"))

		if i.Size != "" {
			fmt.Fprintf(b, " %s", i.Size)
		}

		if i.State == tracker.StateWaiting && i.Waiting.Ref != "" {
			fmt.Fprintf(b, " waits %s", i.Waiting.Ref)
		}

		fmt.Fprintf(b, ": %s\n", i.Title)
	}

	return nil
}
