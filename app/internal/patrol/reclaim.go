package patrol

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"patrol/internal/dispatch"
	"patrol/internal/features"
	"patrol/internal/mrwatch"
	"patrol/internal/store"
	"patrol/internal/web"
)

var errUnknownClass = errors.New("unknown class")

// reclaimRuns are the Keep, Held and Drop of every class the core binds, by class name.
func (p *Patrol) reclaimRuns() map[string]features.Reclaim {
	cfg := p.cfg
	if cfg == nil {
		cfg = &Config{}
	}

	repo := mrwatch.NewRepository(p.db).WithGoneGrace(cfg.GoneGrace)

	return map[string]features.Reclaim{dispatch.ClassMREvents: {
		Keep: cmp.Or(cfg.EventKeep, mrwatch.EventRetention),
		Held: func(ctx context.Context, now time.Time, keep time.Duration) (features.Held, error) {
			n, err := repo.StaleEvents(ctx, now, keep)

			return features.Held{Count: int(n)}, err
		},
		Drop: func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
			n, err := repo.StaleEvents(ctx, now, keep)
			if err != nil {
				return "", err
			}

			err = store.Tx(ctx, p.db, func(ctx context.Context, tx *sql.Tx) error { return repo.Prune(ctx, tx, now, keep) })

			return features.SweepText(int(n), "old MR events"), err
		},
	}}
}

// Unowned are the tables of the schema and the entries of the work dir, its issues and the run dir that no class or module names.
func (p *Patrol) Unowned(ctx context.Context) (features.Owned, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT name FROM sqlite_master
		WHERE type = 'table' AND name NOT LIKE 'sqlite\_%' ESCAPE '\' ORDER BY name`)
	if err != nil {
		return features.Owned{}, fmt.Errorf("list tables: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var tables []string

	for rows.Next() {
		var name string

		if err = rows.Scan(&name); err != nil {
			return features.Owned{}, fmt.Errorf("list tables: %w", err)
		}

		tables = append(tables, name)
	}

	if err = rows.Err(); err != nil {
		return features.Owned{}, fmt.Errorf("list tables: %w", err)
	}

	return p.modules().Unowned(tables, workEntries(p.paths.Work, p.paths.Run)), nil
}

// workEntries are the slash paths of what lies directly in the work dir, in issues, and in the run dir, the last under ".run/".
func workEntries(work, run string) []string {
	var out []string

	for _, dir := range []string{"", "issues"} {
		list, _ := os.ReadDir(filepath.Join(work, dir))
		for _, e := range list {
			out = append(out, path.Join(dir, e.Name()))
		}
	}

	list, _ := os.ReadDir(run)
	for _, e := range list {
		out = append(out, path.Join(".run", e.Name()))
	}

	return out
}

// Reclaims are the bound modules that keep classes, in manifest order.
func (p *Patrol) Reclaims() []features.Module {
	var out []features.Module

	mods := p.modules().Modules()
	for i := range mods {
		if len(mods[i].Reclaim) > 0 {
			out = append(out, mods[i])
		}
	}

	return out
}

// dropFeature drops the classes of the feature that its prune job owns, journals what each removed and joins the
// failures, each named by its class.
func (p *Patrol) dropFeature(ctx context.Context, feature string) error {
	var errs []error

	now := time.Now()

	mods := p.modules().Modules()

	for i := range mods {
		if mods[i].Name != feature {
			continue
		}

		for _, c := range mods[i].Reclaim {
			if c.OnRequest {
				continue
			}

			text, err := c.Drop(ctx, now, c.Keep)
			p.notePrune(ctx, feature, text)

			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", c.Class, err))
			}
		}
	}

	return errors.Join(errs...)
}

// cleanKeep is the keep Clean applies to c: none for a Settled class, its own Keep otherwise.
func cleanKeep(c *features.Reclaim) time.Duration {
	if c.Settled {
		return 0
	}

	return c.Keep
}

// noKeep is the keep a fresh start applies to every class.
func noKeep(*features.Reclaim) time.Duration { return features.FreshKeep }

// cleanClasses drops the named classes and returns what each held. An unknown name drops nothing; a class that fails
// is joined into the error and left out of the result.
func (p *Patrol) cleanClasses(ctx context.Context, names []string) ([]web.CleanupClass, error) {
	return p.dropClasses(ctx, names, cleanKeep)
}

// dropClasses is cleanClasses at the keep keepOf gives each class.
func (p *Patrol) dropClasses(
	ctx context.Context, names []string, keepOf func(*features.Reclaim) time.Duration,
) ([]web.CleanupClass, error) {
	byName := map[string]web.CleanupClass{}
	for _, row := range p.cleanupRows() {
		byName[row.Class] = row
	}

	runs := map[string]features.Reclaim{}

	mods := p.Reclaims()
	for i := range mods {
		for _, c := range mods[i].Reclaim {
			runs[c.Class] = c
		}
	}

	for _, name := range names {
		if _, ok := runs[name]; !ok {
			return nil, fmt.Errorf("%w: no class %q", errUnknownClass, name)
		}
	}

	var (
		out  []web.CleanupClass
		errs []error
	)

	now := time.Now()

	for _, name := range slices.Compact(slices.Sorted(slices.Values(names))) {
		c := runs[name]
		keep := keepOf(&c)

		h, err := c.Held(ctx, now, keep)
		if err == nil {
			_, err = c.Drop(ctx, now, keep)
		}

		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))

			continue
		}

		row := byName[name]
		row.Count, row.Bytes = h.Count, h.Bytes
		out = append(out, row)
	}

	return out, errors.Join(errs...)
}
