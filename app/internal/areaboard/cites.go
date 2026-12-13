package areaboard

import (
	"context"
	"fmt"
	"time"
)

// citeWindow is how far back the design rules' cites are counted; journal_keep holds them that long.
const citeWindow = 30 * 24 * time.Hour

// CountCites caches the design rules' cites for the designer's card.
func (b *Board) CountCites(ctx context.Context) error {
	t := b.h.Tracker()
	if t == nil {
		return nil
	}

	cites, err := t.DesignCites(ctx, time.Now().Add(-citeWindow).Unix())
	if err != nil {
		return fmt.Errorf("rule cites: %w", err)
	}

	b.cites.Store(&cites)

	return nil
}

// CitesStamp moves when a count changes the cached cites; it takes no lock, as ErrorTakes reads the stamp under mu.
func (b *Board) CitesStamp() string {
	c := b.cites.Load()
	if c == nil {
		return ""
	}

	return fmt.Sprint(*c)
}
