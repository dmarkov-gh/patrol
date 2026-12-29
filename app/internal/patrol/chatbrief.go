package patrol

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/agents"
	"patrol/internal/area"
	"patrol/internal/areabrief"
	"patrol/internal/sandboxset"
)

const (
	chatBriefLine = "The queued messages below stay for your area's next run after this chat closes.\n"
	chatActRules  = "Act through `scripts/patrol agent act -f FILE`, FILE a JSON answer in your folder: patrol carries it " +
		"out at once as it does a run's answer and prints what it did and refused; an answer that does not fit is carried " +
		"out in no part. `result` and `report` are required. `replies` marks the `#ID` messages this chat got. Close the " +
		"chat with `scripts/patrol chat done -f FILE`, its answer the last one and its `report` the chat's result. The fields:\n"
)

// chatBrief is the state a run of the agent's area reads, for its chat run: no answer rules, and nothing taken, marked
// or started; false for an agent without an area.
func (p *Patrol) chatBrief(ctx context.Context, agent string, run int64) (brief string, ok bool, err error) {
	a, ok := p.cfg.Areas.Get(agent)
	if !ok {
		return "", false, nil
	}

	var b strings.Builder

	fmt.Fprintf(&b, "Chat run #%d of %s (%s), scope %s.%s\n%s", run, a.Title, a.Agent, a.Scope, areabrief.ExpertClause(p.manifest, a.Agent),
		chatBriefLine)
	b.WriteString(agents.DocsLine(p.paths.Root, a.Docs))

	lb, leads := p.areaBrief().LeaderBriefOf(ctx, &a, true)

	b.WriteString(chatActRules)

	if leads {
		b.WriteString(areabrief.LeaderRules + lb.Rules + areabrief.LeaderIssuesRule() + areabrief.AnswerRules())
	} else {
		_, finding, _ := areabrief.RuleSet(p.manifest, &a, p.areaBrief().Targets(a.Agent))
		b.WriteString(finding + areabrief.AnswerRules())
	}

	p.areaBrief().Sends(&b, &a, nil)

	steps := []func(*strings.Builder) error{
		func(b *strings.Builder) error { return p.areaBrief().ExpectRule(ctx, b) },
		func(b *strings.Builder) error { return p.areaBrief().SubscriptionList(ctx, b, &a) },
		func(b *strings.Builder) error { return p.briefQueued(ctx, b, a.Agent) },
		func(b *strings.Builder) error { return p.areaBrief().Asks(ctx, b, a.Agent) },
		func(b *strings.Builder) error { return p.areaBrief().OpenIssues(ctx, b, &a) },
		func(b *strings.Builder) error { return p.areaBrief().Plans(ctx, b, a.Agent, area.KindChat, nil) },
		func(b *strings.Builder) error {
			fmt.Fprintf(b, "\nYour folder: %s; keep in `notes.md` there what your next run should know.\n",
				filepath.Join(p.paths.Root, sandboxset.AgentDir(a.Agent)))
			p.areaBrief().NotesText(b, a.Agent, area.KindChat)

			return nil
		},
	}

	if leads {
		steps = append(steps, lb.Own, lb.Deep)
	}

	for _, f := range steps {
		if f == nil {
			continue
		}

		if ferr := f(&b); ferr != nil {
			return "", true, ferr
		}
	}

	return b.String(), true, nil
}

// briefQueued lists the messages and notices waiting for the agent's next run, leaving them queued.
func (p *Patrol) briefQueued(ctx context.Context, b *strings.Builder, agent string) error {
	runs := p.areaRuns()

	people, failures, hunts, err := p.areaRunner().Waiting(ctx, runs, agent, false)
	if err != nil {
		return err
	}

	if waiting := slices.Concat(people, failures, hunts); len(waiting) > 0 {
		b.WriteString("\nQueued messages, still waiting for your next run:\n")

		for i := range waiting {
			fmt.Fprintln(b, p.areaBrief().MessageLine(&waiting[i]))
		}
	}

	queued, err := runs.Messages(ctx, agent, queuedCountMax, true)
	if err != nil {
		return err
	}

	header := false

	for i := range queued {
		if !queued[i].ReadsOnly() {
			continue
		}

		if !header {
			b.WriteString("\nUnread notices, which need no reply:\n")

			header = true
		}

		fmt.Fprintln(b, p.areaBrief().MessageLine(&queued[i]))
	}

	return nil
}
