package features

import (
	"encoding/json"
	"fmt"
	"slices"
)

// AdvisedSwitch is a switch an agent may recommend a value of, as its feature's row holds it.
type AdvisedSwitch struct {
	Feature, Key, Doc string
	Values            []string
}

// advisedOf are the marked switches of m.
func advisedOf(m *Module) []AdvisedSwitch {
	var out []AdvisedSwitch

	for i := range m.Switches {
		s := &m.Switches[i]
		if !s.Advised {
			continue
		}

		a := AdvisedSwitch{Feature: m.Name, Key: s.Key, Doc: s.Doc}
		for _, c := range s.Values {
			a.Values = append(a.Values, c.Value)
		}

		out = append(out, a)
	}

	return out
}

// AdvisedSwitches are the marked switches of the built-in features in page order.
func (m *Manifest) AdvisedSwitches() []AdvisedSwitch {
	var out []AdvisedSwitch

	for _, name := range m.names {
		out = append(out, m.rows[name].Advised...)
	}

	return out
}

// Advised is the marked switch key and its feature.
func (r *Registry) Advised(key string) (feature string, s Switch, ok bool) {
	for i := range r.mods {
		for k := range r.mods[i].Switches {
			if s := r.mods[i].Switches[k]; s.Advised && s.Key == key {
				return r.mods[i].Name, s, true
			}
		}
	}

	return "", Switch{}, false
}

// SetsAdvised says command sets a value of a marked switch.
func (r *Registry) SetsAdvised(command string) bool {
	for i := range r.mods {
		if slices.ContainsFunc(r.mods[i].Switches, func(s Switch) bool {
			return s.Advised && slices.ContainsFunc(s.Values, func(c Choice) bool { return c.Command == command })
		}) {
			return true
		}
	}

	return false
}

// ChoiceLine is the command line that sets c, `COMMAND ARG`.
func (r *Registry) ChoiceLine(c Choice) (string, error) {
	cmd, ok := r.cmds[c.Command]
	if !ok {
		return "", fmt.Errorf("%w: no command %q sets %q", ErrModule, c.Command, c.Value)
	}

	args := make(map[string]json.RawMessage, len(c.Args))

	for name, v := range c.Args {
		raw, err := json.Marshal(v)
		if err != nil {
			return "", fmt.Errorf("%s: field %q: %w", c.Command, name, err)
		}

		args[name] = raw
	}

	line, err := cmd.Line(args)
	if err != nil {
		return "", err
	}

	return c.Command + " " + line, nil
}
