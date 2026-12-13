package patrol

import (
	"context"
	"encoding/json"
	"fmt"

	"patrol/internal/features"
)

// Pin is the pin named widget of the feature's module, else of its parent's.
func (p *Patrol) Pin(feature, widget string) (features.Pin, bool) {
	return p.modules().Pin(feature, widget)
}

// CommandWhy is why a pin of the feature may not run cmd with args, "" when it may: cmd is no page command of the
// feature's module, the feature is blocked, or the command refuses args. A refresh is judged by the pin's feature.
func (p *Patrol) CommandWhy(feature, cmd string, args map[string]any) string {
	c, why := p.modules().CommandWhy(feature, cmd, p.blocked)
	if why != "" {
		return why
	}

	if !c.Page {
		return fmt.Sprintf("%s is no page command of %s", cmd, feature)
	}

	raw := make(map[string]json.RawMessage, len(args))

	for name, v := range args {
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprintf("%s: field %q: %v", cmd, name, err)
		}

		raw[name] = b
	}

	if _, err := c.Line(raw); err != nil {
		return err.Error()
	}

	return ""
}

// sidebarRows are the modules' sidebar rows, less those whose command may not run now.
func (p *Patrol) sidebarRows(ctx context.Context) []features.SidebarRow {
	return p.modules().SidebarRows(ctx, p.blocked)
}

// blocked is why the feature's commands do not run, "" when they do: the switch the user turned off or a dangerous
// capability the config does not grant.
func (p *Patrol) blocked(feature string) string {
	if by := p.switchedBy(feature); by != "" {
		return errSwitchedOff(by).Error()
	}

	if lacks := features.CapLacks(features.Set{feature: p.Features()[feature]}); len(lacks) > 0 {
		return fmt.Sprintf("%s lacks %s: allow it in config.yml under %s.allow", feature, lacks[0].Verb, feature)
	}

	return ""
}
