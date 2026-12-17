package patrol

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"patrol/internal/areabrief"
	"patrol/internal/dashboard"
	"patrol/internal/leader"
	"patrol/internal/tasks"
	"patrol/internal/tasktracker"
	"patrol/internal/tracker"
)

const (
	foremanRules = "- `threads` on a part, `threads.threads` each open discussion of its team review once: `fix` for a " +
		"code change, `question` for one only the user can answer, else a reply the editor drafts; `note` what the coder " +
		"or the editor should know. `hold` with `task` and `text` why keeps the task's new parts from being taken; " +
		"`unhold` with `task` lifts it. `rebase` on a pushed part, `text` what the coder should know, has patrol rebase " +
		"its branch onto fresh origin default before code reruns and ship force-push it.\n" +
		"- `tasks`, each a new task to offer the user from free requests: `title`, `why` and `requests`, their ids. Requests " +
		"of one offer stay out of the next deep pass until the user says No or the chat closes without a task.\n"
)

// foremanBrief is the foreman's share: the active tasks with their parts, the autostart queue and the led epics with
// their next task, then stuck parts and Jira drift, and once a day stuck stages and debriefs; deep and daily read what own listed.
func (p *Patrol) foremanBrief(ctx context.Context) *areabrief.LeaderBrief {
	var (
		list  []tasks.Task
		parts map[string][]tracker.Item
		st    tasktracker.Statuses
	)

	own := func(b *strings.Builder) error {
		var err error
		if list, err = p.tasks.List(ctx); err != nil {
			return err
		}

		p.board.View(func(n *dashboard.Board) { st = n.Statuses })

		if parts, err = p.activeParts(ctx, list); err != nil {
			return err
		}

		leader.BriefTasks(b, list, parts, p.held(), p.intake().On(ctx, leader.Foreman), p.cfg.Leaders.Foreman.Slots)
		leader.BriefQueue(b, list, &st)
		leader.BriefEpics(b, list, &st)

		return nil
	}

	deep := func(b *strings.Builder) error {
		leader.BriefStuck(b, parts, time.Now(), p.cfg.Leaders.Foreman.StuckAfter)
		leader.BriefDrift(b, list, parts, &st)

		if err := p.briefRequests(ctx, b); err != nil {
			return err
		}

		return p.briefMREdits(ctx, b)
	}

	daily := func(b *strings.Builder) error {
		leader.BriefStuckStages(b, list, time.Now(), p.cfg.Leaders.Foreman.StuckAfter)

		return p.areaBrief().Debriefs(ctx, b)
	}

	return &areabrief.LeaderBrief{Name: "Foreman", Rules: foremanRules, Own: own, Deep: deep, Daily: daily}
}

const (
	// mrEdits caps the edited MR texts one deep pass lists and marks read.
	mrEdits           = 10
	mrEditDescription = 1500
	// mrEditLead is the bytes of a description kept before its first difference.
	mrEditLead = 200
)

// briefMREdits lists the MR texts the user changed before the ship sent them; with none it writes nothing.
func (p *Patrol) briefMREdits(ctx context.Context, b *strings.Builder) error {
	edits, err := p.tracker.UnreadMREdits(ctx, mrEdits)
	if err != nil || len(edits) == 0 {
		return err
	}

	b.WriteString("\nMR texts the user edited (patrol marks them read):\n")

	line := func(s string) string { return strings.Join(strings.Fields(s), " ") }

	for i := range edits {
		e := &edits[i]
		fmt.Fprintf(b, "- %s %s\n", e.Task, e.Repo)

		if e.Agent.Subject != e.Sent.Subject {
			fmt.Fprintf(b, "  subject, agent: %s\n  subject, sent: %s\n", line(e.Agent.Subject), line(e.Sent.Subject))
		}

		if e.Agent.Description != e.Sent.Description {
			agent, sent := mrEditExcerpts(e.Agent.Description, e.Sent.Description)
			fmt.Fprintf(b, "  description, agent: %s\n  description, sent: %s\n", agent, sent)
		}
	}

	return nil
}

// mrEditExcerpts cuts both texts from shortly before their first difference, each on one line with its breaks as \n.
func mrEditExcerpts(agent, sent string) (agentCut, sentCut string) {
	from := 0
	for from < len(agent) && from < len(sent) && agent[from] == sent[from] {
		from++
	}

	from = max(0, from-mrEditLead)
	for from > 0 && from < len(agent) && !utf8.RuneStart(agent[from]) {
		from--
	}

	excerpt := func(s string) string {
		out := strings.NewReplacer("\r\n", `\n`, "\n", `\n`).Replace(s[from:])
		out = strings.ReplaceAll(areabrief.Clip(out, mrEditDescription), "\n", " ")

		if from > 0 {
			return "…" + out
		}

		return out
	}

	return excerpt(agent), excerpt(sent)
}

// activeParts are the parts of each active task.
func (p *Patrol) activeParts(ctx context.Context, list []tasks.Task) (map[string][]tracker.Item, error) {
	out := map[string][]tracker.Item{}

	for k := range list {
		if t := &list[k]; leader.ActiveTask(t) {
			parts, err := p.tracker.Parts(ctx, t.Key)
			if err != nil {
				return nil, err
			}

			out[t.Key] = parts
		}
	}

	return out, nil
}

// held is why the flow handed each item to its leader.
func (p *Patrol) held() map[int64]string {
	if p.runner == nil {
		return map[int64]string{}
	}

	return p.runner.Held()
}
