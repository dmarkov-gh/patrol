package release

import (
	"context"
	"slices"

	"patrol/internal/card"
)

// JournalMR notes the user's act on the MR in the journal of the task it belongs to, else patrol-wide.
func (p *Releaser) JournalMR(ctx context.Context, url, text string) {
	p.host.Note(ctx, p.TaskOf(ctx, url), text)
}

// TaskOf is the task key of the MR's card, "" when no card has it.
func (p *Releaser) TaskOf(ctx context.Context, url string) string {
	key, _, _ := p.cardOf(ctx, url)

	return key
}

// cardOf is the key of the task card and the repo of the row holding the MR url; "" for an unknown MR.
func (p *Releaser) cardOf(ctx context.Context, url string) (key, repo string, err error) {
	cards, err := p.cards.Load(ctx)
	if err != nil {
		return "", "", err
	}

	for i := range cards {
		j := slices.IndexFunc(slices.Concat(cards[i].Worktrees, cards[i].Done), func(r card.Row) bool { return r.URL == url })
		if j >= 0 {
			return cards[i].Key, slices.Concat(cards[i].Worktrees, cards[i].Done)[j].Repo, nil
		}
	}

	return "", "", nil
}
