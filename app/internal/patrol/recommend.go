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
	"patrol/internal/features"
	"patrol/internal/proposal"
)

// maxAdvice bounds each text of a recommendation, in characters.
const maxAdvice = 300

var errAdvice = errors.New("recommendation refused")

// recommend files a setting recommendation of run as a proposal the user decides: of a config.yml key, which patrol
// writes, or of a switch, whose key has no dot.
func (p *Patrol) recommend(ctx context.Context, run *area.Run, s *area.SettingAdvice) (int64, error) {
	if !strings.Contains(s.Key, ".") {
		return p.recommendSwitch(ctx, run, s)
	}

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

// recommendSwitch files a value of a marked switch, which only the user's own command sets.
func (p *Patrol) recommendSwitch(ctx context.Context, run *area.Run, s *area.SettingAdvice) (int64, error) {
	_, sw, ok := p.modules().Advised(s.Key)
	if !ok {
		return 0, fmt.Errorf("%w: %q", config.ErrNotAllowed, s.Key)
	}

	i := slices.IndexFunc(sw.Values, func(c features.Choice) bool { return c.Value == s.Value && c.Command != "" })
	if i < 0 {
		return 0, fmt.Errorf("%w: %s does not take %q", config.ErrValue, s.Key, s.Value)
	}

	rec, err := adviceTexts(run.Area, s)
	if err != nil {
		return 0, err
	}

	if p.proposals == nil || p.paths == nil {
		return 0, fmt.Errorf("%w: patrol has no proposal store", errAdvice)
	}

	if rec.Was, err = sw.InEffect(ctx); err != nil {
		return 0, fmt.Errorf("switch %s: %w", s.Key, err)
	}

	if rec.Was == s.Value {
		return 0, fmt.Errorf("%w: %s is already %s", errAdvice, s.Key, s.Value)
	}

	if rec.Command, err = p.modules().ChoiceLine(sw.Values[i]); err != nil {
		return 0, err
	}

	rec.Value = s.Value

	added, err := p.proposals.Add(ctx, &proposal.Draft{
		Target: proposal.Plain, Root: p.paths.Root, Path: s.Key, Direct: true, Author: cmp.Or(run.Session, run.Area),
		Why: fmt.Sprintf("%s: %s → %s", s.Key, rec.Was, rec.Value), Setting: s.Key, Recommendation: rec,
	})
	if err != nil {
		return 0, err
	}

	return added.ID, nil
}

// settleSwitch closes as applied the open recommendation that the user's command `cmd arg` just followed.
func (p *Patrol) settleSwitch(ctx context.Context, cmd, arg string) error {
	if p.proposals == nil || !p.modules().SetsAdvised(cmd) {
		return nil
	}

	if _, err := p.proposals.SettleSwitch(ctx, cmd+" "+strings.TrimSpace(arg), p.proposalHooks); err != nil {
		return fmt.Errorf("the switch is set, its recommendation stays open: %w", err)
	}

	return nil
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

	rec, err := adviceTexts(agent, s)
	if err != nil {
		return nil, nil, err
	}

	rec.Value, rec.Entry = value, p.entryOf(&key)

	return &key, rec, nil
}

// adviceTexts is the recommendation with the agent's read_after and texts, each within its bounds, and no value yet.
func adviceTexts(agent string, s *area.SettingAdvice) (*proposal.Recommendation, error) {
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

	return &proposal.Recommendation{Agent: agent, Why: s.Why, Reading: s.Reading, Expect: s.Expect, Risk: s.Risk,
		ReadAfter: s.ReadAfter}, nil
}

// hidden is a character that breaks a line or reorders what the user reads.
func hidden(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == '\u2028' || r == '\u2029'
}
