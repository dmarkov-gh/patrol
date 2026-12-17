package patrol

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"patrol/internal/area"
	"patrol/internal/dashboard"
	"patrol/internal/instruction"
	"patrol/internal/leader"
	"patrol/internal/session"
)

// StartOffer opens the chat that files the task of offer id and answers the offer once it runs.
func (p *Patrol) StartOffer(ctx context.Context, id int64) error {
	o, err := p.instructions.OfferByID(ctx, id)
	if err != nil {
		return err
	}

	running, err := p.chatRuns(ctx, o.Session)
	if err != nil {
		return err
	}

	if !running {
		_, err = p.newChat(ctx, session.ChatPick{}, requestPrompt(o.Title, o.Why, o.Requests), func(chat string) error {
			return p.instructions.HoldOffer(ctx, id, chat)
		})
		if err != nil {
			return err
		}
	}

	if !running || o.State == instruction.OfferOpen {
		if serr := p.instructions.StartOffer(ctx, id); serr != nil {
			return serr
		}
	}

	if running {
		return p.sessions.Focus(ctx, o.Session)
	}

	return nil
}

// DeclineOffer closes the requests of offer id with the user's reason.
func (p *Patrol) DeclineOffer(ctx context.Context, id int64, reason string) error {
	return p.instructions.DeclineOffer(ctx, id, reason)
}

// StartRequest opens the chat that files a task from the request id alone; a proposed one is approved first.
func (p *Patrol) StartRequest(ctx context.Context, id int64) error {
	x, err := p.instructions.Get(ctx, id)
	if err != nil {
		return err
	}

	if !p.instructions.Startable(&x) {
		return fmt.Errorf("#%d: %w", id, instruction.ErrNotFree)
	}

	if x.State == instruction.StateProposed {
		if aerr := p.instructions.Approve(ctx, id); aerr != nil {
			return aerr
		}
	}

	_, err = p.newChat(ctx, session.ChatPick{}, requestPrompt(x.Text, "", []instruction.Instruction{x}), func(chat string) error {
		return p.instructions.StartRequest(ctx, id, chat)
	})

	return err
}

func (p *Patrol) chatRuns(ctx context.Context, name string) (bool, error) {
	if name == "" {
		return false, nil
	}

	s, err := p.sessions.Get(ctx, name)

	return err == nil && s != nil && s.State == session.StateRunning, err
}

// requestPrompt is the first prompt of the chat that files a task from requests.
func requestPrompt(title, why string, requests []instruction.Instruction) string {
	var b strings.Builder

	fmt.Fprintf(&b, "/task-new %s\n", title)

	if why != "" {
		fmt.Fprintf(&b, "\nWhy: %s\n", why)
	}

	b.WriteString("\nThe task settles these requests:\n")

	for i := range requests {
		x := &requests[i]
		fmt.Fprintf(&b, "- #%d (%s): %s\n", x.ID, strings.Join(openRepos(x), ", "), x.Text)

		if x.Detail != "" {
			fmt.Fprintf(&b, "  Read its detail: `scripts/patrol instruction show %d`\n", x.ID)
		}
	}

	b.WriteString("\nFile one task for them, never an epic: only the merge of the task that took a request closes it.\n" +
		"`scripts/patrol chat done KEY` marks them taken by KEY, also when KEY is an existing task that covers them. " +
		"Closing the chat without it frees them.\n")

	return b.String()
}

// openRepos are the repos of x no task has and none is done in.
func openRepos(x *instruction.Instruction) []string {
	var out []string

	for _, m := range x.Marks {
		if m.Task == "" && m.DoneAt == 0 {
			out = append(out, m.Repo)
		}
	}

	return out
}

// briefRequests lists by repo the requests free to become a task; with none it writes nothing.
func (p *Patrol) briefRequests(ctx context.Context, b *strings.Builder) error {
	if p.instructions == nil {
		return nil
	}

	requests, guides, err := p.instructions.FreeFor(ctx, p.areaBrief().ReaderOfAgent(leader.Foreman, area.KindDeep))
	if err != nil {
		return err
	}

	writeByRepo(b, "Free requests by repo:", requests)
	writeByRepo(b, "Guides untaken for over "+dashboard.Span(p.cfg.GuideAfter)+", by repo:", guides)

	return nil
}

// writeByRepo lists list under heading by the free repos of each; with none it writes nothing.
func writeByRepo(b *strings.Builder, heading string, list []instruction.Instruction) {
	if len(list) == 0 {
		return
	}

	byRepo := map[string][]*instruction.Instruction{}

	for i := range list {
		for _, m := range list[i].Marks {
			if m.Free() {
				byRepo[m.Repo] = append(byRepo[m.Repo], &list[i])
			}
		}
	}

	fmt.Fprintf(b, "\n%s\n", heading)

	told := map[int64]bool{}

	for _, repo := range slices.Sorted(maps.Keys(byRepo)) {
		fmt.Fprintf(b, "%s:\n", repo)

		for _, x := range byRepo[repo] {
			if told[x.ID] {
				fmt.Fprintf(b, "- #%d, as above\n", x.ID)

				continue
			}

			told[x.ID] = true

			b.WriteString(requestLine(x))
		}
	}
}

func requestLine(x *instruction.Instruction) string {
	line := fmt.Sprintf("- #%d [%s] %s (%s old, by %s)", x.ID, x.State, x.Text,
		dashboard.Span(time.Since(time.Unix(x.CreatedAt, 0))), x.Source)

	if x.Detail != "" {
		line += " [detail]"
	}

	if x.AskOff && x.State == instruction.StateOn {
		line += " [may ask off]"
	}

	return line + "\n"
}
