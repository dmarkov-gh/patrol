package tracker

import (
	"context"
	"slices"

	"patrol/internal/contract"
)

// briefFindings lists the blockers of the briefedRounds: for the designer without a review round the coder has yet to
// answer, for the coder only the openRounds, each blocker once, then the findings the user picked.
func briefFindings(ctx context.Context, b *brief) error {
	open := openRounds(b.steps)

	if b.role != RoleCoder {
		for _, c := range briefedRounds(b.steps) {
			if b.role == RoleDesigner && c.Step == StepReview && slices.Contains(open, c) {
				continue
			}

			b.roundList(c, "blockers to fix", contract.Lines(contract.Only(c.Output.Findings, contract.SeverityBlocker)))
		}

		return nil
	}

	required, err := b.s.RequiredFindings(ctx, b.item.ID, b.steps)
	if err != nil {
		return err
	}

	listed := slices.Clone(required)

	for _, c := range open {
		blockers := unlisted(contract.Only(c.Output.Findings, contract.SeverityBlocker), listed)
		listed = append(listed, blockers...)
		b.roundList(c, "blockers to fix", contract.Lines(blockers))
	}

	b.list("findings the user chose to fix, required whatever their severity; any alternative their fix offers, "+
		"leaving it included, is void", contract.Lines(required))

	return nil
}

// unlisted are the findings whose path and text none in listed has.
func unlisted(findings, listed []contract.Finding) []contract.Finding {
	return slices.DeleteFunc(slices.Clone(findings), func(f contract.Finding) bool {
		return slices.ContainsFunc(listed, func(g contract.Finding) bool { return f.Path == g.Path && f.Text == g.Text })
	})
}

// briefRiders lists the shoulds and nits of the open review and design rounds that briefFindings left out, each once.
func briefRiders(ctx context.Context, b *brief) error {
	skip, err := b.s.AcceptedFindings(ctx, b.item.ID)
	if err != nil {
		return err
	}

	required, err := b.s.RequiredFindings(ctx, b.item.ID, b.steps)
	if err != nil {
		return err
	}

	listed := slices.Concat(required, BriefedBlockers(b.steps))

	for _, c := range openRounds(b.steps) {
		shoulds := unlisted(ridersOf(c, contract.SeverityShould, skip), listed)
		listed = append(listed, shoulds...)
		b.roundList(c, "shoulds to fix", contract.Lines(shoulds))

		nits := unlisted(ridersOf(c, contract.SeverityNit, skip), listed)
		listed = append(listed, nits...)
		b.roundList(c, "nits to fix", contract.Lines(nits))
	}

	return nil
}
