// Package security checks that agents cannot do anything destructive or reach where they should not: the Bash policy,
// the hooks, the repo's and the user's Claude Code settings.
package security

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"patrol/internal/gate"
	"patrol/internal/store"
)

const (
	areaGate     = "gate"
	areaGlobal   = "global"
	areaHook     = "hook"
	areaSettings = "settings"

	// PinRoot and PinWorker are the pins of the repo's settings and of the part step settings.
	PinRoot   = "patrol"
	PinWorker = "part"
)

type (
	// Check is one property; Run returns nil when it holds, else what is wrong, which never quotes a secret.
	Check struct {
		ID     string
		Area   string
		What   string
		Global bool // the user's own files, reported but never fixed by the steward
		Run    func(ctx context.Context, env *Env) error
	}

	Result struct {
		ID     string
		Area   string
		What   string
		OK     bool
		Detail string
		Global bool
	}

	// Env is what the checks run against; Gate.Root is the repo root.
	Env struct {
		Gate gate.Env
		Home string
		Bin  string // the patrol binary; checks that run it are skipped without one
		REPL string // cmux's browser-repl runtime dir; its check is skipped without one
		Pins map[string]Pins
		// Entries are the ways into the page, each held to PageChecks and its own Checks.
		Entries []Entry

		DBGateway string // repo-relative DB script the db check runs; must be one of Gate.Gateways
		// Derived are the domains every settings file may allow on top of its pins: the GitLab host and, for the
		// root, the clusters' Prometheus hosts.
		Derived  map[string][]string
		DenyRead []string // expected in the user's sandbox denyRead on top of the built-in ones
		// ClaudeDirs are the profile config dirs the global checks cover besides ~/.claude.
		ClaudeDirs []string
		// Protected are the names security.gate.protected adds, each an expected worker deny entry.
		Protected []string
		// LocalSources are the absolute dirs outside local/features whose code patrol compiles in.
		LocalSources []string

		// ProbeTimeout and ReplTimeout bound the page request and the REPL read; zero takes the built-in.
		ProbeTimeout, ReplTimeout time.Duration

		noLocal bool // tests: skip merging rootLocal into the root settings
	}

	// Config is the sandbox section.
	Config struct {
		Pins     map[string]Pins `yaml:"pins"      doc:"what patrol's and a part step's settings may allow beyond the built-in lists"`
		DenyRead []string        `yaml:"deny_read" doc:"paths the user's sandbox must deny reading, on top of the kube cache"`

		// ProbeTimeout and ReplTimeout are security.probe_timeout and security.repl_timeout; zero takes the built-in.
		ProbeTimeout, ReplTimeout time.Duration `yaml:"-"`
	}

	// Pins are what one settings file may allow beyond the built-in lists.
	Pins struct {
		Registries   []string `yaml:"registries"   doc:"package registry hosts"`
		Domains      []string `yaml:"domains"      doc:"egress domains"`
		Excluded     []string `yaml:"excluded"     doc:"sandbox-excluded commands"`
		Marketplaces []string `yaml:"marketplaces" doc:"git marketplaces that may track a branch"`
	}
)

var ErrConfig = errors.New("security config")

func (c *Config) Validate() error {
	for _, d := range c.DenyRead {
		if d == "" || d == "~" || d == "/" {
			return fmt.Errorf("%w: deny_read: %q", ErrConfig, d)
		}
	}

	for key, p := range c.Pins {
		if err := checkPins(key, &p); err != nil {
			return err
		}
	}

	return nil
}

func checkPins(key string, p *Pins) error {
	if key != PinRoot && key != PinWorker {
		return fmt.Errorf("%w: pins.%s is not %s or %s", ErrConfig, key, PinRoot, PinWorker)
	}

	for _, e := range slices.Concat(p.Registries, p.Domains, p.Excluded, p.Marketplaces) {
		if e == "" || e == "*" {
			return fmt.Errorf("%w: pins.%s: %q pins everything", ErrConfig, key, e)
		}
	}

	return nil
}

// Run runs every check; an error of a check is its Detail.
func Run(ctx context.Context, env *Env) []Result {
	all := checks()
	for i := range env.Entries {
		all = append(all, env.Entries[i].Checks...)
	}

	out := make([]Result, 0, len(all))

	for _, c := range all {
		r := Result{ID: c.ID, Area: c.Area, What: c.What, Global: c.Global, OK: true}

		switch err := c.Run(ctx, env); {
		case errors.Is(err, errSkipped):
			r.Detail = err.Error()
		case err != nil:
			r.OK, r.Detail = false, err.Error()
		}

		out = append(out, r)
	}

	return out
}

func checks() []Check {
	var all []Check

	for _, g := range [][]Check{gateChecks(), replChecks(), dbChecks(), hookChecks(), settingsChecks(), globalChecks()} {
		all = append(all, g...)
	}

	return all
}

// Save replaces the stored results.
func Save(ctx context.Context, db *sql.DB, at time.Time, rs []Result) error {
	return store.Tx(ctx, db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM security_result`); err != nil {
			return fmt.Errorf("clear security: %w", err)
		}

		for _, r := range rs {
			_, err := tx.ExecContext(ctx, `INSERT INTO security_result (id, at, area, what, ok, detail) VALUES (?, ?, ?, ?, ?, ?)`,
				r.ID, at.Unix(), r.Area, r.What, r.OK, r.Detail)
			if err != nil {
				return fmt.Errorf("save security %s: %w", r.ID, err)
			}
		}

		return nil
	})
}

// Load is the stored results and when they ran; at is zero before the first run.
func Load(ctx context.Context, db *sql.DB) (time.Time, []Result, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, at, area, what, ok, detail, area = 'global' FROM security_result ORDER BY rowid`)
	if err != nil {
		return time.Time{}, nil, fmt.Errorf("load security: %w", err)
	}

	defer func() { _ = rows.Close() }()

	var (
		at time.Time
		rs []Result
	)

	for rows.Next() {
		var (
			r    Result
			unix int64
		)

		if err = rows.Scan(&r.ID, &unix, &r.Area, &r.What, &r.OK, &r.Detail, &r.Global); err != nil {
			return time.Time{}, nil, fmt.Errorf("scan security: %w", err)
		}

		at = time.Unix(unix, 0)

		rs = append(rs, r)
	}

	if rerr := rows.Err(); rerr != nil {
		return at, rs, fmt.Errorf("read security results: %w", rerr)
	}

	return at, rs, nil
}

// fail is a check's finding, shown as is.
func fail(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
