package features

import (
	"context"
	"database/sql"
	"time"
)

// UserOff are the features off by their switch, turned off by the user or new, with the time; nil without a database.
func UserOff(ctx context.Context, db *sql.DB) map[string]time.Time {
	if db == nil {
		return nil
	}

	rows, err := db.QueryContext(ctx, `SELECT feature, at FROM feature_off`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	out := map[string]time.Time{}

	for rows.Next() {
		var (
			name string
			at   int64
		)
		if rows.Scan(&name, &at) == nil {
			out[name] = time.Unix(at, 0)
		}
	}

	if rows.Err() != nil {
		return nil
	}

	return out
}

// SidebarHidden are the features whose sidebar block the user hid; nil without a database.
func SidebarHidden(ctx context.Context, db *sql.DB) map[string]bool {
	return nameSet(ctx, db, `SELECT feature FROM feature_hidden`)
}

// nameSet are the names a one-column query returns; nil without a database.
func nameSet(ctx context.Context, db *sql.DB, query string, args ...any) map[string]bool {
	if db == nil {
		return nil
	}

	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()

	out := map[string]bool{}

	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			out[name] = true
		}
	}

	if rows.Err() != nil {
		return nil
	}

	return out
}

// SwitchedBy maps each feature that is off, or needs one through its needs, to the feature whose switch is off.
func SwitchedBy(fs Set, off map[string]time.Time) map[string]string {
	out := map[string]string{}

	var root func(name string, path map[string]bool) string

	root = func(name string, path map[string]bool) string {
		if _, ok := off[name]; ok {
			return name
		}

		if path[name] {
			return ""
		}

		path[name] = true
		defer delete(path, name)

		for _, need := range fs[name].Needs {
			if r := root(need, path); r != "" {
				return r
			}
		}

		return ""
	}

	for name := range fs {
		if r := root(name, map[string]bool{}); r != "" {
			out[name] = r
		}
	}

	return out
}

// Switchable says the user may turn the feature off: it is no core feature and no core feature needs it.
func Switchable(fs Set, name string) bool {
	if fs[name].Class == ClassCore {
		return false
	}

	for other := range fs {
		if fs[other].Class == ClassCore && needsThrough(fs, other, name, map[string]bool{}) {
			return false
		}
	}

	return true
}

func needsThrough(fs Set, from, target string, seen map[string]bool) bool {
	if seen[from] {
		return false
	}

	seen[from] = true

	for _, need := range fs[from].Needs {
		if need == target || needsThrough(fs, need, target, seen) {
			return true
		}
	}

	return false
}
