package patrol

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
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
	key, rec, err := p.adviceOf(run.Area, s)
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

	out, now, err := setInEffect(hooks, data, key, rec)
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
func setInEffect(h proposal.Hooks, data []byte, key *config.AllowedKey, rec *proposal.Recommendation) (
	out []byte, now string, err error,
) {
	if h.Effective == nil {
		return nil, "", fmt.Errorf("%w: the settings in effect are unknown", errAdvice)
	}

	if now, err = h.ValueIn(data, key.Key); err != nil {
		return nil, "", err
	}

	if c, cerr := key.Canonical(now); cerr == nil && c == rec.Value {
		return nil, "", fmt.Errorf("%w: %s is already %s", errAdvice, key.Key, rec.Value)
	}

	out, _, err = h.Set(data, key.Key, rec.Value, rec.Entry)
	if errors.Is(err, proposal.ErrOtherSetting) {
		err = fmt.Errorf("%w: %w", errAdvice, err)
	}

	return out, now, err
}

// setting is the allowed key of the built-in features named name.
func (p *Patrol) setting(name string) (config.AllowedKey, bool) {
	if p.manifest == nil {
		return config.AllowedKey{}, false
	}

	all := p.manifest.Settings()

	i := slices.IndexFunc(all, func(k config.AllowedKey) bool { return k.Key == name })
	if i < 0 {
		return config.AllowedKey{}, false
	}

	return all[i], true
}

// entryOf are the built-in values of the map entry holding key, nil for a key outside one.
func (p *Patrol) entryOf(key *config.AllowedKey) map[string]string {
	sec := p.manifest.Section(key.Feature)

	e, ok := sec.(interface{ SettingEntries() []string })
	path := strings.TrimPrefix(key.Key, key.Feature+".")

	if !ok || !slices.Contains(e.SettingEntries(), path) {
		return nil
	}

	return config.EntryDefaults(sec, path[:strings.LastIndexByte(path, '.')])
}

// adviceOf checks what the agent wrote and gives the value its canonical form.
func (p *Patrol) adviceOf(agent string, s *area.SettingAdvice) (*config.AllowedKey, *proposal.Recommendation, error) {
	key, ok := p.setting(s.Key)
	if !ok {
		return nil, nil, fmt.Errorf("%w: %q", config.ErrNotAllowed, s.Key)
	}

	value, err := key.Canonical(s.Value)
	if err != nil {
		return nil, nil, err
	}

	if d, derr := time.ParseDuration(s.ReadAfter); derr != nil || d <= 0 {
		return nil, nil, fmt.Errorf("%w: read_after takes a duration above 0, not %q", errAdvice, s.ReadAfter)
	}

	for _, f := range []struct{ name, text string }{
		{"why", s.Why}, {"reading", s.Reading}, {"expect", s.Expect}, {"risk", s.Risk},
	} {
		switch {
		case strings.TrimSpace(f.text) == "":
			return nil, nil, fmt.Errorf("%w: %s is empty", errAdvice, f.name)
		case utf8.RuneCountInString(f.text) > maxAdvice:
			return nil, nil, fmt.Errorf("%w: %s is over %d characters", errAdvice, f.name, maxAdvice)
		case strings.ContainsFunc(f.text, hidden):
			return nil, nil, fmt.Errorf("%w: %s takes one line without control or bidi characters", errAdvice, f.name)
		}
	}

	return &key, &proposal.Recommendation{Agent: agent, Value: value, Why: s.Why, Reading: s.Reading, Expect: s.Expect,
		Risk: s.Risk, ReadAfter: s.ReadAfter, Entry: p.entryOf(&key)}, nil
}

// hidden is a character that breaks a line or reorders what the user reads.
func hidden(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
}
