// Package leader keeps what the three leaders, steward, foreman and inspector, share: their intake.
package leader

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"patrol/internal/tracker"
)

const (
	Steward   = tracker.RoleSteward
	Foreman   = tracker.RoleForeman
	Inspector = tracker.RoleInspector
)

// StateOn and StateOff are how commands name an intake's state.
const (
	StateOn  = "on"
	StateOff = "off"
)

var ErrLeader = errors.New("not a leader")

// OnOff names the state.
func OnOff(on bool) string {
	if on {
		return StateOn
	}

	return StateOff
}

// Leaders are the agents that take work: issues, tasks, reviews.
func Leaders() []string { return []string{Steward, Foreman, Inspector} }

// IsLeader says agent is one of Leaders.
func IsLeader(agent string) bool { return slices.Contains(Leaders(), agent) }

type (
	Intake struct {
		DB  *sql.DB
		Now func() time.Time
	}

	// State is a leader's intake; a leader nobody turned on is off.
	State struct {
		Leader string `json:"leader"`
		On     bool   `json:"on"`
		By     string `json:"by,omitempty"`
		At     int64  `json:"at,omitempty"`
	}
)

// Set turns the leader's intake on or off; by is who asked.
func (in *Intake) Set(ctx context.Context, leader string, on bool, by string) error {
	if !IsLeader(leader) {
		return fmt.Errorf("%w: %q", ErrLeader, leader)
	}

	_, err := in.DB.ExecContext(ctx, `INSERT INTO intake (leader, "on", by, at) VALUES (?, ?, ?, ?)
		ON CONFLICT (leader) DO UPDATE SET "on" = excluded."on", by = excluded.by, at = excluded.at`,
		leader, on, by, in.now().Unix())
	if err != nil {
		return fmt.Errorf("intake %s: %w", leader, err)
	}

	return nil
}

// Get is the leader's intake.
func (in *Intake) Get(ctx context.Context, leader string) (State, error) {
	s := State{Leader: leader}

	err := in.DB.QueryRowContext(ctx, `SELECT "on", by, at FROM intake WHERE leader = ?`, leader).Scan(&s.On, &s.By, &s.At)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return s, fmt.Errorf("intake %s: %w", leader, err)
	}

	return s, nil
}

// On says the leader takes work now; a failed read says no.
func (in *Intake) On(ctx context.Context, leader string) bool {
	s, err := in.Get(ctx, leader)

	return err == nil && s.On
}

// All is every leader's intake, in Leaders order.
func (in *Intake) All(ctx context.Context) ([]State, error) {
	out := make([]State, 0, len(Leaders()))

	for _, l := range Leaders() {
		s, err := in.Get(ctx, l)
		if err != nil {
			return nil, err
		}

		out = append(out, s)
	}

	return out, nil
}

func (in *Intake) now() time.Time {
	if in.Now == nil {
		return time.Now()
	}

	return in.Now()
}
