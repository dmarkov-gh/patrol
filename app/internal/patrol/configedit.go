package patrol

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"patrol/internal/dashboard"
	"patrol/internal/proposal"
)

var (
	errConfigEdit   = errors.New("nothing written")
	errConfigWaits  = errors.New("config.yml is written, but the value is not in effect yet")
	errNoForm       = errors.New("not a key the page edits")
	errConfigMoved  = errors.New("config.yml changed since the page showed it; the row now shows the file's value")
	errConfigBroken = errors.New("config.yml changed since the page showed it, and patrol could not load it")
)

// EditConfig runs `config-set KEY HASH [VALUE]`: it sets a key of Settings in the config.yml the page showed under HASH,
// or with no VALUE takes the key back to its default; a live key is then in effect, any other waits for a reload.
func (p *Patrol) EditConfig(ctx context.Context, arg string) error {
	f := strings.Fields(arg)
	if len(f) != 2 && len(f) != 3 {
		return fmt.Errorf("bad argument %q", arg)
	}

	err := p.editConfig(ctx, f[0], f[1], strings.Join(f[2:], ""))

	// After a refusal too: the page reads the file's values and hash again.
	checked := p.CheckConfigFile(ctx)

	switch {
	case errors.Is(err, proposal.ErrMoved) && !p.configInEffect():
		err = errConfigBroken
	case errors.Is(err, proposal.ErrMoved):
		err = errConfigMoved
	}

	if err != nil {
		return fmt.Errorf("%w: %w", errConfigEdit, err)
	}

	if checked != nil {
		return fmt.Errorf("%w: %w", errConfigWaits, checked)
	}

	if !p.configInEffect() {
		return errConfigWaits
	}

	return nil
}

func (p *Patrol) editConfig(ctx context.Context, name, seen, value string) error {
	key, ok := p.setting(name)
	if !ok {
		return fmt.Errorf("%w: %s", errNoForm, name)
	}

	if value != "" {
		var err error
		if value, err = key.Typed(value); err != nil {
			return err
		}
	}

	hooks := p.proposalHooks(&proposal.Proposal{Target: proposal.Plain, Root: p.paths.Root, Path: proposal.ConfigFile, Setting: name})

	return proposal.EditSetting(ctx, p.paths.Root, seen, proposal.Edit{Key: name, Value: value, Entry: p.entryOf(&key)}, hooks)
}

// configInEffect says the last pass of config.yml loaded it and put its live keys in effect.
func (p *Patrol) configInEffect() bool {
	p.cfgMu.Lock()
	defer p.cfgMu.Unlock()

	refused := false

	p.board.View(func(b *dashboard.Board) { _, refused = b.Problems[failConfig] })

	return p.cfgSeen != nil && !refused
}
