package patrol

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"patrol/internal/area"
	"patrol/internal/config"
	"patrol/internal/proposal"
)

// maxAdvice bounds each text of a recommendation, in characters.
const maxAdvice = 300

var errAdvice = errors.New("recommendation refused")

// recommend files a setting recommendation of run as a config.yml proposal the user decides; patrol writes the file.
func (p *Patrol) recommend(ctx context.Context, run *area.Run, s *area.SettingAdvice) (int64, error) {
	rec, err := adviceOf(run.Area, s)
	if err != nil {
		return 0, err
	}

	if p.proposals == nil || p.paths == nil {
		return 0, fmt.Errorf("%w: patrol has no proposal store", errAdvice)
	}

	data, sum, err := proposal.Current(p.paths.Root, proposal.ConfigFile)
	if err != nil {
		return 0, err
	}

	if sum == "" {
		return 0, fmt.Errorf("%w: there is no %s", errAdvice, proposal.ConfigFile)
	}

	if blocked := p.proposals.SettingBlocked(ctx, p.proposals.Querier(), s.Key); blocked != nil {
		return 0, blocked
	}

	pr := &proposal.Proposal{Target: proposal.Plain, Root: p.paths.Root, Path: proposal.ConfigFile, Setting: s.Key,
		Recommendation: rec}
	hooks := p.proposalHooks(pr)

	out, now, err := setInEffect(hooks, data, s.Key, rec.Value)
	if err != nil {
		return 0, err
	}

	if hooks.Check != nil {
		if err = hooks.Check(ctx, pr, out); err != nil {
			return 0, fmt.Errorf("%s refused: %w", proposal.ConfigFile, err)
		}
	}

	added, err := p.proposals.Add(ctx, &proposal.Draft{
		Target: pr.Target, Root: pr.Root, Path: pr.Path, Data: out, Direct: true, Author: cmp.Or(run.Session, run.Area),
		Why: fmt.Sprintf("%s: %s → %s", s.Key, cmp.Or(now, "unset"), rec.Value), Setting: s.Key, Recommendation: rec,
	})
	if err != nil {
		return 0, err
	}

	return added.ID, nil
}

// setInEffect is data with key set and the value in effect before; a value already in effect is refused.
func setInEffect(h proposal.Hooks, data []byte, key, value string) (out []byte, now string, err error) {
	if h.Effective == nil {
		return nil, "", fmt.Errorf("%w: the settings in effect are unknown", errAdvice)
	}

	if now, err = h.ValueIn(data, key); err != nil {
		return nil, "", err
	}

	if c, cerr := config.Canonical(key, now); cerr == nil && c == value {
		return nil, "", fmt.Errorf("%w: %s is already %s", errAdvice, key, value)
	}

	out, _, err = h.Set(data, key, value)
	if errors.Is(err, proposal.ErrOtherSetting) {
		err = fmt.Errorf("%w: %w", errAdvice, err)
	}

	return out, now, err
}

// adviceOf checks what the agent wrote and gives the value its canonical form.
func adviceOf(agent string, s *area.SettingAdvice) (*proposal.Recommendation, error) {
	value, err := config.Canonical(s.Key, s.Value)
	if err != nil {
		return nil, err
	}

	if d, derr := time.ParseDuration(s.ReadAfter); derr != nil || d <= 0 {
		return nil, fmt.Errorf("%w: read_after takes a duration above 0, not %q", errAdvice, s.ReadAfter)
	}

	for _, f := range []struct{ name, text string }{
		{"why", s.Why}, {"reading", s.Reading}, {"expect", s.Expect}, {"risk", s.Risk},
	} {
		switch {
		case strings.TrimSpace(f.text) == "":
			return nil, fmt.Errorf("%w: %s is empty", errAdvice, f.name)
		case utf8.RuneCountInString(f.text) > maxAdvice:
			return nil, fmt.Errorf("%w: %s is over %d characters", errAdvice, f.name, maxAdvice)
		case strings.ContainsFunc(f.text, hidden):
			return nil, fmt.Errorf("%w: %s takes one line without control or bidi characters", errAdvice, f.name)
		}
	}

	return &proposal.Recommendation{Agent: agent, Value: value, Why: s.Why, Reading: s.Reading, Expect: s.Expect,
		Risk: s.Risk, ReadAfter: s.ReadAfter}, nil
}

// hidden is a character that breaks a line or reorders what the user reads.
func hidden(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
}
