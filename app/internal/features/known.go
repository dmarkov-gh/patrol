package features

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"patrol/internal/store"
	"patrol/internal/tracker"
)

// ByNew is the `by` of the feature_off row patrol writes for a new feature, which waits for the user's on or off.
const ByNew = tracker.RolePatrol

// NeedsRow is a feature's row of ui/src/api/needs.json.
type NeedsRow struct {
	Needs []string `json:"needs"`
	Class string   `json:"class,omitempty"`
	Was   []string `json:"was,omitempty"`
}

// OffWhy words why a feature is off by the switch of the feature by, new when that one waits to be turned on.
func OffWhy(by string, isNew bool) string {
	switch {
	case by == "":
		return ""
	case isNew:
		return "new, waits to be turned on: " + by
	}

	return "turned off by you: " + by
}

// NewOff are the new features that wait to be turned on; nil without a database.
func NewOff(ctx context.Context, db *sql.DB) map[string]bool {
	return nameSet(ctx, db, `SELECT feature FROM feature_off WHERE by = ?`, ByNew)
}

// SyncKnown records the features of fs as known and turns off each one of builtin that was not, unless it starts on; it
// returns those it turned off. With none known yet it turns none off. A renamed feature takes over its former name's rows.
func SyncKnown(ctx context.Context, db *sql.DB, fs Set, builtin []string) (waiting []string, err error) {
	err = store.Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		known, kerr := knownFeatures(ctx, tx)
		if kerr != nil {
			return kerr
		}

		first := len(known) == 0

		if rerr := takeRenamed(ctx, tx, fs, known); rerr != nil {
			return rerr
		}

		for _, name := range slices.Sorted(maps.Keys(fs)) {
			if known[name] {
				continue
			}

			if _, xerr := tx.ExecContext(ctx, `INSERT INTO feature_known (feature, at) VALUES (?, unixepoch())`, name); xerr != nil {
				return fmt.Errorf("record %s: %w", name, xerr)
			}

			if first || !slices.Contains(builtin, name) || startsOn(fs, known, name) {
				continue
			}

			off, oerr := turnOffNew(ctx, tx, name)
			if oerr != nil {
				return oerr
			}

			if off {
				waiting = append(waiting, name)
			}
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("known features: %w", err)
	}

	return waiting, nil
}

func knownFeatures(ctx context.Context, tx *sql.Tx) (map[string]bool, error) {
	names, err := store.All(ctx, tx, func(s store.Scanner) (string, error) {
		var name string

		err := s.Scan(&name)

		return name, err
	}, `SELECT feature FROM feature_known`)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}

	out := make(map[string]bool, len(names))
	for _, name := range names {
		out[name] = true
	}

	return out, nil
}

// turnOffNew turns the new feature off; false when it already has an off row.
func turnOffNew(ctx context.Context, tx *sql.Tx, name string) (bool, error) {
	res, err := tx.ExecContext(ctx, `INSERT INTO feature_off (feature, by, at) VALUES (?, ?, unixepoch())
		ON CONFLICT (feature) DO NOTHING`, name, ByNew)
	if err != nil {
		return false, fmt.Errorf("turn %s off: %w", name, err)
	}

	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("turn %s off: %w", name, err)
	}

	return n > 0, nil
}

// takeRenamed moves the rows of each known former name to the feature that has it now, in the tables and in known.
func takeRenamed(ctx context.Context, tx *sql.Tx, fs Set, known map[string]bool) error {
	for _, name := range slices.Sorted(maps.Keys(fs)) {
		if known[name] {
			continue
		}

		k := slices.IndexFunc(fs[name].Was, func(old string) bool { return known[old] })
		if k < 0 {
			continue
		}

		old := fs[name].Was[k]

		for _, q := range []string{
			`UPDATE OR REPLACE feature_known SET feature = ? WHERE feature = ?`,
			`UPDATE OR REPLACE feature_off SET feature = ? WHERE feature = ?`,
			`UPDATE OR REPLACE feature_hidden SET feature = ? WHERE feature = ?`,
		} {
			if _, err := tx.ExecContext(ctx, q, name, old); err != nil {
				return fmt.Errorf("rename %s to %s: %w", old, name, err)
			}
		}

		delete(known, old)

		known[name] = true
	}

	return nil
}

// startsOn says a feature outside known starts on: it is not Switchable, or a known feature of fs needs it.
func startsOn(fs Set, known map[string]bool, name string) bool {
	if !Switchable(fs, name) {
		return true
	}

	for other := range fs {
		if known[other] && needsThrough(fs, other, name, map[string]bool{}) {
			return true
		}
	}

	return false
}

// NewStartingOn are the features that lane's needs.json adds to base's and that start on, sorted; a renamed one is not new.
// It reads only the names of base.
func NewStartingOn(base, lane []byte) ([]string, error) {
	var was map[string]json.RawMessage
	if err := json.Unmarshal(base, &was); err != nil {
		return nil, fmt.Errorf("base: %w", err)
	}

	var rows map[string]NeedsRow
	if err := json.Unmarshal(lane, &rows); err != nil {
		return nil, fmt.Errorf("lane: %w", err)
	}

	inBase := func(name string) bool {
		_, ok := was[name]

		return ok
	}

	fs, known := make(Set, len(rows)), map[string]bool{}

	for name, r := range rows {
		fs[name] = Feature{Class: r.Class, Needs: r.Needs}
		known[name] = inBase(name) || slices.ContainsFunc(r.Was, inBase)
	}

	var out []string

	for _, name := range slices.Sorted(maps.Keys(fs)) {
		if !known[name] && startsOn(fs, known, name) {
			out = append(out, name)
		}
	}

	return out, nil
}

// checkWas refuses a former name that is a feature of set or that two features list.
func checkWas(set Set) error {
	owner := map[string]string{}

	for _, name := range slices.Sorted(maps.Keys(set)) {
		for _, old := range set[name].Was {
			if _, ok := set[old]; ok {
				return fmt.Errorf("%w %s: its former name %s is a feature", ErrModule, name, old)
			}

			if first, dup := owner[old]; dup {
				return fmt.Errorf("%w %s: its former name %s is also %s's", ErrModule, name, old, first)
			}

			owner[old] = name
		}
	}

	return nil
}
