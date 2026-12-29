package patrol

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/leader"
	"patrol/internal/queue"
	"patrol/internal/store"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// failConfig is the board problem of a config.yml the running build refuses.
const failConfig = "config"

// AdvicePrefix starts the text of the subscription an applied recommendation leaves its agent.
const AdvicePrefix = "The user applied your recommendation: "

// cfgStamp is the mtime and size of config.yml at the last check.
type cfgStamp struct {
	mtime int64
	size  int64
}

// liveConfig is how an edit of config.yml acts without a reload; all three are set or none.
type liveConfig struct {
	limits  func() (*queue.Config, *leader.Config, error) // of the file on disk
	live    func(section, key string) bool
	publish func(disk *web.ConfigView)
}

// configStamp is the stamp of config.yml now; ok is false for no file.
func (p *Patrol) configStamp() (s cfgStamp, ok bool) {
	fi, err := os.Stat(config.File(p.paths.Root))
	if err != nil {
		return s, false
	}

	return cfgStamp{mtime: fi.ModTime().UnixNano(), size: fi.Size()}, true
}

// CheckConfigFile runs `config check` of this build when config.yml's mtime or size moved since the last pass; a
// refusal is a board problem and one patrol.error, a later pass of the file clears it and puts its live keys in effect.
func (p *Patrol) CheckConfigFile(ctx context.Context) error {
	p.cfgMu.Lock()
	defer p.cfgMu.Unlock()

	stamp, ok := p.configStamp()
	if !ok || p.cfgSeen != nil && *p.cfgSeen == stamp {
		return nil
	}

	p.cfgSeen = &stamp

	run := p.configCheck
	if run == nil {
		run = p.runConfigCheck
	}

	msg, err := run(ctx)
	if err != nil {
		p.board.Failf(ctx, failConfig, "config.yml, edited %s, is refused by this build: %s; the next start fails",
			time.Unix(0, stamp.mtime).Format("15:04"), cmp.Or(msg, err.Error()))
		p.setPending(nil)

		return nil
	}

	p.board.Dismiss(failConfig)

	if !p.applyFile(ctx, stamp) {
		p.cfgSeen = nil
	}

	return nil
}

// failSettings is the board problem of settings patrol could not read or keep.
const failSettings = "config-settings"

// SetConfigViews gives patrol the views of config.yml as loaded and as on disk; set it before the loop.
func (p *Patrol) SetConfigViews(running, disk func() (*web.ConfigView, error)) {
	p.runningView, p.diskView = running, disk
}

// SetLiveConfig has an edit of config.yml put its live keys in effect: limits reads the file on disk, live says a row
// acts without a reload, publish hands the page the file's view. Set it before the loop.
func (p *Patrol) SetLiveConfig(limits func() (*queue.Config, *leader.Config, error), live func(section, key string) bool,
	publish func(disk *web.ConfigView),
) {
	p.liveConfig = liveConfig{limits: limits, live: live, publish: publish}
}

// Settings are the values of a config view.
func Settings(v *web.ConfigView) []tracker.Setting {
	var out []tracker.Setting

	for _, sec := range v.Sections {
		for i := range sec.Rows {
			r := &sec.Rows[i]
			out = append(out, tracker.Setting{Section: sec.Name, Key: r.Key, Value: r.Value, Set: r.Set})
		}
	}

	return out
}

// noteSettings keeps the settings this start runs and journals what changed since the last one.
func (p *Patrol) noteSettings(ctx context.Context) {
	if p.runningView == nil {
		return
	}

	v, err := p.runningView()
	if err != nil {
		p.board.Failf(ctx, failSettings, "settings in effect: %v", err)

		return
	}

	p.cfgMu.Lock()
	defer p.cfgMu.Unlock()

	p.running = Settings(v)

	if err = p.journalSettings(ctx, p.running, p.running); err != nil {
		p.board.Failf(ctx, failSettings, "settings in effect: %v", err)
	}
}

// journalSettings journals what rows change since the last ones journaled, then ends the advice whose value file, the
// settings of config.yml, no longer has.
func (p *Patrol) journalSettings(ctx context.Context, rows, file []tracker.Setting) error {
	if err := p.tracker.ConfigStarted(ctx, rows); err != nil {
		return err
	}

	now := map[string]string{}
	for _, r := range file {
		now[r.Section+"."+r.Key] = r.Value
	}

	return store.Tx(ctx, p.db, func(ctx context.Context, tx *sql.Tx) error {
		return bus.EndOvertaken(ctx, tx, tracker.EventConfigChanged, AdvicePrefix, now, time.Now().Unix())
	})
}

// applyFile puts the live keys of config.yml, checked at stamp, in effect and names on the board the other keys that
// differ from the running ones; false asks for another pass. Under cfgMu.
func (p *Patrol) applyFile(ctx context.Context, stamp cfgStamp) bool {
	if p.diskView == nil {
		return true
	}

	if p.running == nil {
		return false
	}

	v, err := p.diskView()
	if err != nil {
		p.board.Failf(ctx, failSettings, "settings of config.yml: %v", err)

		return false
	}

	if p.liveConfig.limits != nil {
		if applied, err := p.applyLive(ctx, v, stamp); err != nil || !applied {
			if err != nil {
				p.board.Failf(ctx, failSettings, "settings of config.yml: %v", err)
			}

			return false
		}
	}

	var keys []string
	for _, c := range tracker.DiffSettings(p.running, Settings(v)) {
		keys = append(keys, c.Section+"."+c.Key)
	}

	p.board.Dismiss(failSettings)
	p.setPending(keys)

	return true
}

// setPending names on the board the keys of config.yml that wait for a reload; the proposals that wrote them show it.
func (p *Patrol) setPending(keys []string) {
	var same bool

	p.board.View(func(b *dashboard.Board) { same = slices.Equal(b.ConfigPending, keys) })
	p.board.SetConfigPending(keys)

	if !same {
		p.Push(keyProposals)
	}
}

// applyLive journals the live keys of the file's view v, then swaps the limits; false: the file moved since its check.
func (p *Patrol) applyLive(ctx context.Context, v *web.ConfigView, stamp cfgStamp) (bool, error) {
	issues, leaders, err := p.liveConfig.limits()
	if err != nil {
		return false, err
	}

	if now, ok := p.configStamp(); !ok || now != stamp {
		return false, nil
	}

	file := Settings(v)
	rows := p.withLive(file)

	if len(tracker.DiffSettings(p.running, rows)) > 0 {
		if err := p.journalSettings(ctx, rows, file); err != nil {
			return false, err
		}
	}

	p.running = rows

	if p.limits() != nil {
		p.runner.SetRunning(limitsOf(p.runner.Levels().WithLive(issues), leaders))
	}

	p.liveConfig.publish(v)

	return true, nil
}

// withLive are the running settings with the live rows of file in place of theirs.
func (p *Patrol) withLive(file []tracker.Setting) []tracker.Setting {
	out := make([]tracker.Setting, 0, len(file))

	for _, r := range p.running {
		if !p.liveConfig.live(r.Section, r.Key) {
			out = append(out, r)
		}
	}

	for _, r := range file {
		if p.liveConfig.live(r.Section, r.Key) {
			out = append(out, r)
		}
	}

	return out
}

// runConfigCheck runs this binary's `config check`; a refusal is its message and the error.
func (p *Patrol) runConfigCheck(ctx context.Context) (string, error) {
	bin, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("executable: %w", err)
	}

	cmd := exec.CommandContext(ctx, bin, "config", "check")
	cmd.Dir = p.paths.Root

	out, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(out)), "patrol:")), err
	}

	return "", nil
}
