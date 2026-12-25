package patrol

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"patrol/internal/bus"
	"patrol/internal/config"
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

// CheckConfigFile runs `config check` of this build when config.yml's mtime or size moved since the last pass; a
// refusal is a board problem and one patrol.error, a later pass of the file clears it.
func (p *Patrol) CheckConfigFile(ctx context.Context) error {
	fi, err := os.Stat(config.File(p.paths.Root))
	if err != nil {
		return nil //nolint:nilerr // no file: nothing to refuse
	}

	stamp := cfgStamp{mtime: fi.ModTime().UnixNano(), size: fi.Size()}

	p.cfgMu.Lock()
	seen := p.cfgSeen
	p.cfgSeen = &stamp
	p.cfgMu.Unlock()

	if seen != nil && *seen == stamp {
		return nil
	}

	run := p.configCheck
	if run == nil {
		run = p.runConfigCheck
	}

	msg, err := run(ctx)
	if err != nil {
		p.board.Failf(ctx, failConfig, "config.yml, edited %s, is refused by this build: %s; the next start fails",
			fi.ModTime().Format("15:04"), cmp.Or(msg, err.Error()))
		p.board.SetConfigPending(nil)

		return nil
	}

	p.board.Dismiss(failConfig)
	p.notePending(ctx)

	return nil
}

// failSettings is the board problem of settings patrol could not read or keep.
const failSettings = "config-settings"

// SetConfigViews gives patrol the views of config.yml as loaded and as on disk; set it before the loop.
func (p *Patrol) SetConfigViews(running, disk func() (*web.ConfigView, error)) {
	p.runningView, p.diskView = running, disk
}

// Settings are the values of a config view.
func Settings(v *web.ConfigView) []tracker.Setting {
	var out []tracker.Setting

	for _, sec := range v.Sections {
		for _, r := range sec.Rows {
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

	rows := Settings(v)

	p.cfgMu.Lock()
	p.running = rows
	p.cfgMu.Unlock()

	if err = p.tracker.ConfigStarted(ctx, rows); err != nil {
		p.board.Failf(ctx, failSettings, "settings in effect: %v", err)

		return
	}

	now := map[string]string{}
	for _, r := range rows {
		now[r.Section+"."+r.Key] = r.Value
	}

	err = store.Tx(ctx, p.db, func(ctx context.Context, tx *sql.Tx) error {
		return bus.EndOvertaken(ctx, tx, tracker.EventConfigChanged, AdvicePrefix, now, time.Now().Unix())
	})
	if err != nil {
		p.board.Failf(ctx, failSettings, "settings in effect: %v", err)
	}
}

// notePending names on the board the keys of config.yml that differ from the running ones.
func (p *Patrol) notePending(ctx context.Context) {
	p.cfgMu.Lock()
	running := p.running
	p.cfgMu.Unlock()

	if running == nil || p.diskView == nil {
		return
	}

	v, err := p.diskView()
	if err != nil {
		p.board.Failf(ctx, failSettings, "settings of config.yml: %v", err)

		return
	}

	var keys []string
	for _, c := range tracker.DiffSettings(running, Settings(v)) {
		keys = append(keys, c.Section+"."+c.Key)
	}

	p.board.SetConfigPending(keys)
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
