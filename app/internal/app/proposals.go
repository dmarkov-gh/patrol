package app

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/config"
	"patrol/internal/patrol"
	"patrol/internal/proposal"
	"patrol/internal/repocfg"
	"patrol/internal/tracker"
)

// ProposalHooks are the check and the commit a proposal's target adds to its write.
func (a *App) ProposalHooks(p *proposal.Proposal) proposal.Hooks {
	switch p.Target {
	case proposal.Repo:
		return proposal.Hooks{Check: a.Tasks.CheckProposal, Commit: a.Tasks.CommitProposal}
	case proposal.Local:
		return proposal.Hooks{Check: a.checkLocal, Commit: a.commitLocal}
	case proposal.Plain:
		if p.IsSwitch() {
			return proposal.Hooks{Applied: subscribeSwitch}
		}

		h := proposal.Hooks{Check: a.checkPlain, Effective: effectiveSettings}
		if p.Setting != "" {
			h.Applied = subscribeRecommender
		}

		if p.Root == a.Paths.Root && p.Path == proposal.ConfigFile {
			h.Record = a.Patrol.RecordSettings
			h.Running = func(ctx context.Context, _ *proposal.Proposal, data []byte) error {
				return a.Patrol.CheckRunning(ctx, data)
			}
		}

		return h
	case proposal.Lane:
	}

	return proposal.Hooks{Check: proposal.CheckJSON}
}

// effectiveSettings are the values in effect of the config.yml data, by `section.key`.
func effectiveSettings(data []byte) (map[string]string, error) {
	y, err := config.Bytes(data)
	if err != nil {
		return nil, err
	}

	sh, err := readShared(y, os.Stderr)
	if err != nil {
		return nil, err
	}

	secs, err := readSections(y)
	if err != nil {
		return nil, err
	}

	// The values only: ConfigViewOf also reads the whole config of an empty document to mark them.
	out := map[string]string{}
	for _, s := range patrol.Settings(View(y.Path, y.Data, effective(sh, secs), nil)) {
		out[s.Section+"."+s.Key] = s.Value
	}

	return out, nil
}

// subscribeRecommender has the agent told to read its setting again, ReadAfter after the config.changed of the new value:
// a live key's at once, another's at the next start.
func subscribeRecommender(ctx context.Context, tx *sql.Tx, p *proposal.Proposal, old string) error {
	r := p.Recommendation
	if r == nil {
		return nil
	}

	delay, err := time.ParseDuration(r.ReadAfter)
	if err != nil {
		return fmt.Errorf("read_after: %w", err)
	}

	back := again(old)
	if _, bad := config.Scalar(old); bad != nil {
		back = "the key was 0, which `settings` cannot set back: recommend another value, or file an issue to put 0 back"
	}

	section, key, _ := strings.Cut(p.Setting, ".")
	s := &bus.Subscription{
		Subscriber: r.Agent, Kind: tracker.EventConfigChanged, Delay: delay,
		Match: map[string][]string{"section": {section}, "key": {key}, "new": {r.Value}},
		Text:  adviceText(p, cmp.Or(old, "unset"), back),
	}

	if bad := s.Check(); bad != nil {
		return bad
	}

	_, err = bus.SubscribeOn(ctx, tx, s, time.Now().Unix())

	return err
}

// subscribeSwitch has the agent told to read its setting again ReadAfter from now: a switch acts at once.
func subscribeSwitch(ctx context.Context, tx *sql.Tx, p *proposal.Proposal, old string) error {
	delay, err := time.ParseDuration(p.Recommendation.ReadAfter)
	if err != nil {
		return fmt.Errorf("read_after: %w", err)
	}

	now := time.Now()
	s := &bus.Subscription{Subscriber: p.Recommendation.Agent, At: now.Add(delay).Unix(),
		Text: adviceText(p, old, again(old))}

	if bad := s.Check(); bad != nil {
		return bad
	}

	_, err = bus.SubscribeOn(ctx, tx, s, now.Unix())

	return err
}

func again(old string) string { return "recommend " + old + " again in `settings`" }

// adviceText tells the agent of its applied recommendation; back is what to do when the gain is missing.
func adviceText(p *proposal.Proposal, old, back string) string {
	r := p.Recommendation

	return fmt.Sprintf(patrol.AdvicePrefix+"%s %s → %s. You wrote — reading: %q; expected: %q. "+
		"Take the reading again and write it beside what you expected; if the gain is missing, %s.",
		p.Setting, old, r.Value, r.Reading, r.Expect, back)
}

var errRoot = errors.New("not a dir patrol writes proposals in")

// ProposalRoots are the dirs a file outside git may be proposed in: patrol's root, the repos dir, ~/.claude and each
// profile's Claude dir.
func (a *App) ProposalRoots() []string {
	home, _ := os.UserHomeDir()

	return slices.Concat([]string{a.Paths.Root, a.Paths.Repos, filepath.Join(home, ".claude")}, a.Sessions.ConfigDirs())
}

// checkPlain refuses a root patrol does not write in; config.yml goes to a fresh build of main, a .json must parse.
func (a *App) checkPlain(ctx context.Context, p *proposal.Proposal, data []byte) error {
	if !slices.Contains(a.ProposalRoots(), p.Root) {
		return fmt.Errorf("%w: %s", errRoot, p.Root)
	}

	if p.Root == a.Paths.Root && p.Path == proposal.ConfigFile {
		return a.checkConfig(ctx, p, data)
	}

	return proposal.CheckJSON(ctx, p, data)
}

// checkLocal has repositories.yaml parse as the loader reads it; any other file is checked as JSON when it is one.
func (a *App) checkLocal(ctx context.Context, p *proposal.Proposal, data []byte) error {
	if p.Path == repocfg.EntriesFile && !p.Deletes() {
		_, err := repocfg.ParseEntries(data)

		return err
	}

	return proposal.CheckJSON(ctx, p, data)
}

func (a *App) commitLocal(ctx context.Context, p *proposal.Proposal) (string, error) {
	if err := a.Tasks.CommitLocal(ctx, p.Path, "Apply "+p.Path); err != nil {
		return "", err
	}

	return "committed in local/", nil
}

// checkConfig has a fresh build of main load the proposed config.yml: the build an update would start.
func (a *App) checkConfig(ctx context.Context, _ *proposal.Proposal, data []byte) error {
	return config.BuildCheck(ctx, filepath.Join(a.Paths.Root, "app"), data)
}
