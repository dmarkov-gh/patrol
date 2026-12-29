package proposal

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/store"
)

// ErrSwitch is an apply of a recommendation that only the user's own command settles.
var ErrSwitch = errors.New("only your own command sets a switch")

// IsSwitch says p recommends a value of a switch, whose key has no dot, not of a config.yml key.
func (p *Proposal) IsSwitch() bool { return p.Setting != "" && !strings.Contains(p.Setting, ".") }

// refuseSwitch is why Apply does not settle the switch recommendation p.
func refuseSwitch(p *Proposal) error {
	err := fmt.Errorf("%w: press Apply on the card of proposal %d", ErrSwitch, p.ID)
	if p.Recommendation == nil || p.Recommendation.Command == "" {
		return err
	}

	return fmt.Errorf("%w, or run `scripts/patrol %s` in your own terminal", err, p.Recommendation.Command)
}

// SettleSwitch settles as applied the open recommendation of a switch that the user's command line just set and runs its
// Applied hook; nil when none is open.
func (s *Store) SettleSwitch(ctx context.Context, command string, hooks func(*Proposal) Hooks) (*Proposal, error) {
	list, err := s.List(ctx, Filter{States: []State{Open}})
	if err != nil {
		return nil, err
	}

	i := slices.IndexFunc(list, func(p *Proposal) bool {
		return p.IsSwitch() && p.Recommendation != nil && p.Recommendation.Command == command
	})
	if i < 0 {
		return nil, nil //nolint:nilnil // no open recommendation of the switch
	}

	p := list[i]
	applied := hooks(p).Applied

	err = store.Tx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		note := p.Recommendation.Was + " → " + p.Recommendation.Value
		if serr := s.settle(ctx, tx, p, Applied, "user", note, "", Open); serr != nil || applied == nil {
			return serr
		}

		return applied(ctx, tx, p, p.Recommendation.Was)
	})

	switch {
	case errors.Is(err, ErrDecided):
		return nil, nil //nolint:nilnil // another process decided it first
	case err != nil:
		return nil, err
	}

	return p, nil
}
