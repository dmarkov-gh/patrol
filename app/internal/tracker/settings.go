package tracker

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"patrol/internal/journal"
	"patrol/internal/store"
)

// configStartMark names the mark holding the settings of the last start; no prune of marks may match it.
const configStartMark = "config-start"

const (
	settingSet     = "set"
	settingDefault = "default"
)

// Setting is one value in effect of config.yml, a secret already redacted.
type Setting struct {
	Section string `json:"section"`
	Key     string `json:"key"`
	Value   string `json:"value"`
	Set     bool   `json:"set,omitempty"`
}

// SettingChange is one key that differs between two sets of settings; Source is set or default, as the new side has it.
type SettingChange struct {
	At      int64  `json:"-"`
	Section string `json:"section"`
	Key     string `json:"key"`
	Old     string `json:"old"`
	New     string `json:"new"`
	Source  string `json:"source"`
}

// DiffSettings is what changed from old to cur, by section and key; a key on one side only counts when it was set there.
func DiffSettings(old, cur []Setting) []SettingChange {
	type name struct{ section, key string }

	was := make(map[name]Setting, len(old))
	for _, s := range old {
		was[name{s.Section, s.Key}] = s
	}

	source := func(set bool) string {
		if set {
			return settingSet
		}

		return settingDefault
	}

	var out []SettingChange

	for _, s := range cur {
		n := name{s.Section, s.Key}
		o, ok := was[n]
		delete(was, n)

		if ok && o.Value != s.Value || !ok && s.Set {
			out = append(out, SettingChange{Section: s.Section, Key: s.Key, Old: o.Value, New: s.Value, Source: source(s.Set)})
		}
	}

	for _, o := range was {
		if o.Set {
			out = append(out, SettingChange{Section: o.Section, Key: o.Key, Old: o.Value, Source: settingDefault})
		}
	}

	slices.SortFunc(out, func(a, b SettingChange) int {
		return cmp.Or(strings.Compare(a.Section, b.Section), strings.Compare(a.Key, b.Key))
	})

	return out
}

// ConfigStarted journals each setting that differs from the last start's and keeps rows for the next; the first start
// journals none.
func (s *Store) ConfigStarted(ctx context.Context, rows []Setting) error {
	err := s.change(ctx, func(t *txn) error {
		var last string

		err := t.QueryRowContext(ctx, `SELECT value FROM mark WHERE name = ?`, configStartMark).Scan(&last)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("last settings: %w", err)
		}

		if err == nil {
			var old []Setting
			if err = json.Unmarshal([]byte(last), &old); err != nil {
				return fmt.Errorf("last settings: %w", err)
			}

			for _, c := range DiffSettings(old, rows) {
				e := &journal.Event{At: t.at, Kind: EventConfigChanged, Actor: RolePatrol,
					Text: fmt.Sprintf("%s.%s: %s → %s", c.Section, c.Key, c.Old, c.New)}
				if rerr := t.record(ctx, e, c); rerr != nil {
					return rerr
				}
			}
		}

		raw, err := json.Marshal(rows)
		if err != nil {
			return fmt.Errorf("settings: %w", err)
		}

		_, err = t.ExecContext(ctx, `INSERT OR REPLACE INTO mark (name, value, at) VALUES (?, ?, ?)`, configStartMark, string(raw), t.at)
		if err != nil {
			return fmt.Errorf("keep settings: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("config started: %w", err)
	}

	return nil
}

// SettingChanges are the last limit changes of the sections' settings, newest first.
func (s *Store) SettingChanges(ctx context.Context, sections []string, limit int) ([]SettingChange, error) {
	if len(sections) == 0 {
		return nil, nil
	}

	args := []any{EventConfigChanged}
	for _, sec := range sections {
		args = append(args, sec)
	}

	args = append(args, limit)

	scan := func(r store.Scanner) (SettingChange, error) {
		var (
			c   SettingChange
			raw string
			at  int64
		)

		if err := r.Scan(&at, &raw); err != nil {
			return c, err
		}

		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			return c, fmt.Errorf("setting change: %w", err)
		}

		c.At = at

		return c, nil
	}

	out, err := store.All(ctx, s.db, scan, `SELECT at, payload FROM event WHERE kind = ? AND payload ->> 'section' IN (?`+
		strings.Repeat(", ?", len(sections)-1)+`) ORDER BY seq DESC LIMIT ?`, args...)
	if err != nil {
		return nil, fmt.Errorf("setting changes: %w", err)
	}

	return out, nil
}
