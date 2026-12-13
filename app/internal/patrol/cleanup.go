package patrol

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"patrol/internal/dashboard"
	"patrol/internal/diskuse"
	"patrol/internal/journal"
	"patrol/internal/store"
	"patrol/internal/web"
)

// cleanAll is the argument of `cleanup` that names every class.
const cleanAll = "all"

// Cleanup drops one class or all (`cleanup CLASS|all`), journals what went, vacuums the database and recounts the panel.
func (p *Patrol) Cleanup(ctx context.Context, arg string) error { return p.cleanup(ctx, arg) }

func (p *Patrol) cleanup(ctx context.Context, arg string) error {
	names := []string{arg}
	if arg == cleanAll {
		names = names[:0]

		for _, c := range p.cleanupRows() {
			names = append(names, c.Class)
		}
	}

	gone, err := p.cleanClasses(ctx, names)
	if errors.Is(err, errUnknownClass) {
		return err
	}

	var (
		count int
		size  int64
	)

	for i := range gone {
		count += gone[i].Count
		size += gone[i].Bytes
	}

	_, jerr := journal.Record(ctx, p.db, &journal.Event{Kind: dashboard.EventStoreCleaned, Actor: userName,
		Text:    fmt.Sprintf("cleaned %d entries, %s", count, diskuse.Size(size)),
		Payload: journal.JSON(map[string]any{"classes": gone})})
	_, _, verr := store.Vacuum(ctx, p.db)

	return errors.Join(err, jerr, verr, p.refreshCleanup(ctx))
}

// cleanupRows are the reclaim classes in manifest order, with nothing counted.
func (p *Patrol) cleanupRows() []web.CleanupClass {
	var rows []web.CleanupClass

	mods := p.Reclaims()
	for i := range mods {
		for _, c := range mods[i].Reclaim {
			rows = append(rows, web.CleanupClass{Feature: mods[i].Name, Class: c.Class, What: c.What, OnRequest: c.OnRequest, Settled: c.Settled})
		}
	}

	return rows
}

// RefreshCleanup counts what Clean would drop from each class and what a fresh start drops and keeps, and publishes both.
func (p *Patrol) RefreshCleanup(ctx context.Context) error { return p.refreshCleanup(ctx) }

func (p *Patrol) refreshCleanup(ctx context.Context) error {
	var (
		rows []web.CleanupClass
		errs []error
	)

	now := time.Now()

	mods := p.Reclaims()
	for i := range mods {
		for _, c := range mods[i].Reclaim {
			h, err := c.Held(ctx, now, cleanKeep(&c))
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", c.Class, err))
			}

			rows = append(rows, web.CleanupClass{Feature: mods[i].Name, Class: c.Class, What: c.What, Count: h.Count, Bytes: h.Bytes,
				OnRequest: c.OnRequest, Settled: c.Settled})
		}
	}

	plan, err := p.ResetPlan(ctx)
	if err != nil {
		errs = append(errs, err)
	}

	same := false

	p.board.View(func(n *dashboard.Board) {
		same = reflect.DeepEqual(n.Cleanup, rows) && (err != nil || reflect.DeepEqual(n.Reset, &plan))
	})

	if !same {
		p.board.Update(func(n *dashboard.Board) {
			n.Cleanup = rows
			if err == nil {
				n.Reset = &plan
			}
		})
	}

	return errors.Join(errs...)
}
