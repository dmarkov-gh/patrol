package session

import (
	"context"
	"path/filepath"
	"slices"
	"strings"

	"patrol/internal/launch"
)

// Drift is a field of a started session that differs from what its launch asked for.
type Drift struct {
	Field, Want, Got string
}

// Drifts are the fields want names and got holds that differ; a model alias matches its full id, a cwd its symlinked path.
func Drifts(want, got *launch.Facts) []Drift {
	var out []Drift

	for _, f := range []struct {
		field, want, got string
		same             func(a, b string) bool
	}{
		{"cwd", want.Cwd, got.Cwd, sameDir},
		{"agent_type", want.Agent, got.Agent, equal},
		{fieldModel, want.Model, got.Model, SameModel},
		{fieldEffort, want.Effort, got.Effort, equal},
		{"permission_mode", want.Mode, got.Mode, equal},
	} {
		if f.want != "" && f.got != "" && !f.same(f.want, f.got) {
			out = append(out, Drift{Field: f.field, Want: f.want, Got: f.got})
		}
	}

	return out
}

func equal(a, b string) bool { return a == b }

func sameDir(a, b string) bool { return realDir(a) == realDir(b) }

func realDir(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}

	return p
}

// SameModel: a and b, their `[...]` suffixes cut, are equal, or one is a dash segment of the other.
func SameModel(a, b string) bool {
	a, b = bareModel(a), bareModel(b)

	return a == b || slices.Contains(strings.Split(b, "-"), a) || slices.Contains(strings.Split(a, "-"), b)
}

func bareModel(m string) string {
	m, _, _ = strings.Cut(strings.ToLower(m), "[")

	return m
}

// The SessionStart sources whose session runs on its launch's flags; a clear or compact may follow a /model.
const (
	startStartup = "startup"
	startResume  = "resume"
)

// AuditStart stores what the SessionStart of s from source reported on its launch row and returns how it drifts
// from what the launch asked for; a clear, a compact, a session without a launch row or a start reporting what the
// row already holds gives none.
func (m *Sessions) AuditStart(ctx context.Context, s *Session, source string, got *launch.Facts) ([]Drift, error) {
	if source != startStartup && source != startResume {
		return nil, nil
	}

	l, ok, err := m.launches.Of(ctx, s.Name, s.ClaudeID)
	if err != nil || !ok || l.Reported == *got {
		return nil, err
	}

	if rerr := m.launches.Report(ctx, s.Name, s.ClaudeID, got); rerr != nil {
		return nil, rerr
	}

	return Drifts(&l.Expected, got), nil
}
