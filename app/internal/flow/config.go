package flow

import (
	"cmp"
	"errors"
	"fmt"

	"patrol/internal/tracker"
)

type (
	// Config holds the limits of the two kinds of item the flow runs: issues' in the issues section, parts' in tasks.
	Config struct {
		Issues IssueLimits `yaml:"issues" doc:"how many rounds, failures and send-backs an issue may take before it moves up"`
		Parts  PartLimits  `yaml:"parts"  doc:"how many failures a part may take before its leader is told"`
	}

	// IssueLimits bound an issue's rounds before it goes to the steward or the user.
	IssueLimits struct {
		DesignRounds  int `yaml:"design_rounds"  doc:"design check rounds of an issue"`
		CheckFails    int `yaml:"check_fails"    doc:"failed checks in a row before the steward is told"`
		SentBack      int `yaml:"sent_back"      doc:"lead send-backs before the steward is told"`
		RoundsSteward int `yaml:"rounds_steward" doc:"review/design rounds with blocker or should since user's answer before steward is told"`
		RoundsUser    int `yaml:"rounds_user"    doc:"review/design rounds with blocker or should since user's answer before user is asked"`
		ShouldRounds  int `yaml:"should_rounds"  doc:"review or design rounds with only shoulds that send an issue back to the coder"`
		ChecksBlocked int `yaml:"checks_blocked" doc:"checks runs in a row that could not run before the steward is told"`
	}

	// PartLimits bound a part's failures before its leader is told.
	PartLimits struct {
		CheckFails int `yaml:"check_fails" doc:"failed checks or make runs in a row before the foreman is told"`
		CIFails    int `yaml:"ci_fails"    doc:"failed pipelines before the foreman is told"`
	}

	// Limits are the limits of one item as the flow reads them.
	Limits struct {
		DesignRounds  int
		CheckFails    int
		CIFails       int
		SentBack      int
		RoundsSteward int
		RoundsUser    int
		ShouldRounds  int
		ChecksBlocked int
	}
)

var ErrConfig = errors.New("flow config")

// DefaultConfig is the limits of a site that sets none: the issues section's and the tasks section's.
func DefaultConfig() *Config {
	d := DefaultLimits()

	return &Config{
		Issues: IssueLimits{DesignRounds: d.DesignRounds, CheckFails: d.CheckFails, SentBack: d.SentBack,
			RoundsSteward: d.RoundsSteward, RoundsUser: d.RoundsUser, ShouldRounds: d.ShouldRounds, ChecksBlocked: d.ChecksBlocked},
		Parts: PartLimits{CheckFails: d.CheckFails, CIFails: d.CIFails},
	}
}

//nolint:mnd // the section's defaults
func DefaultLimits() Limits {
	return Limits{DesignRounds: 2, CheckFails: 3, CIFails: 2, SentBack: 2, RoundsSteward: 3, RoundsUser: 6, ShouldRounds: 1,
		ChecksBlocked: 2}
}

// For is the limits of an item of the kind: an issue's own, a part's check_fails and ci_fails, the defaults elsewhere.
func (c *Config) For(kind tracker.Kind) Limits {
	l := DefaultLimits()

	switch kind {
	case tracker.KindIssue:
		i := c.Issues
		l.DesignRounds, l.CheckFails, l.SentBack = i.DesignRounds, i.CheckFails, i.SentBack
		l.RoundsSteward, l.RoundsUser, l.ShouldRounds = i.RoundsSteward, i.RoundsUser, i.ShouldRounds
		l.ChecksBlocked = i.ChecksBlocked
	case tracker.KindPart:
		l.CheckFails, l.CIFails = c.Parts.CheckFails, c.Parts.CIFails
	case tracker.KindReview:
		// A review reads no limit but the defaults.
	}

	return l
}

func (c *Config) Validate() error {
	i, p := c.Issues, c.Parts
	if i.DesignRounds <= 0 || i.CheckFails <= 0 || i.SentBack <= 0 || i.ChecksBlocked <= 0 {
		return fmt.Errorf("%w: issues limits design_rounds, check_fails, sent_back and checks_blocked must be above 0", ErrConfig)
	}

	if p.CheckFails <= 0 || p.CIFails <= 0 {
		return fmt.Errorf("%w: tasks limits check_fails and ci_fails must be above 0", ErrConfig)
	}

	if i.RoundsSteward <= 0 || i.RoundsUser <= i.RoundsSteward {
		return fmt.Errorf("%w: issues limits rounds_steward must be above 0 and below rounds_user", ErrConfig)
	}

	if i.ShouldRounds < 0 {
		return fmt.Errorf("%w: issues limits should_rounds must not be negative", ErrConfig)
	}

	return nil
}

// roundLimits are a check's round limits, read only here: blocked rounds before a dispute or a part's leader (the
// shape's, design_rounds for an issue's design), then rounds_steward and rounds_user.
type roundLimits struct{ blocked, steward, user int }

func (in *Input) roundsFor(check string) roundLimits {
	l := in.limits()

	blocked := in.shape().Rounds
	if check == tracker.StepDesign && in.Item.Kind == tracker.KindIssue {
		blocked = l.DesignRounds
	}

	return roundLimits{blocked: max(blocked, 1), steward: l.RoundsSteward, user: l.RoundsUser}
}

// limits are in's limits, the defaults when unset.
func (in *Input) limits() Limits {
	if in.Limits == (Limits{}) {
		return DefaultLimits()
	}

	l := in.Limits
	l.RoundsSteward = cmp.Or(l.RoundsSteward, DefaultLimits().RoundsSteward)
	l.RoundsUser = cmp.Or(l.RoundsUser, DefaultLimits().RoundsUser)
	l.ShouldRounds = cmp.Or(l.ShouldRounds, DefaultLimits().ShouldRounds)
	l.ChecksBlocked = cmp.Or(l.ChecksBlocked, DefaultLimits().ChecksBlocked)

	return l
}
