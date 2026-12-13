package lang

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"patrol/internal/config"
)

const (
	useLanguage = "set Claude's `language` setting"
	useTeam     = "use app.languages.team"

	keyDefault = "default"
	keyUser    = "user"
)

// replacement is what takes the place of a retired key; a work.* key not listed falls to app.languages.team.
func replacement(key string) string {
	if strings.HasPrefix(key, "work.") && key != "work.review.report" {
		return useTeam
	}

	return useLanguage
}

// ReadConfig drops a bad writing guide, user guide or shell with a line each to w: a config error here would break every hook.
func ReadConfig(p config.Parser, w io.Writer) (*Config, error) {
	if err := oldKey(p); err != nil {
		return nil, fmt.Errorf("config app.languages: %w", err)
	}

	cfg := new(Config)

	c, err := config.ReadOptional(p, "app:languages", cfg)
	if !errors.Is(err, ErrGuide) && !errors.Is(err, ErrUserGuide) && !errors.Is(err, ErrShell) {
		return c, err
	}

	if errors.Is(err, ErrGuide) {
		_, _ = fmt.Fprintln(w, "patrol: ignoring", ErrGuide)
		cfg.Guide = ""
	}

	if errors.Is(err, ErrUserGuide) {
		_, _ = fmt.Fprintln(w, "patrol: ignoring", ErrUserGuide)
		cfg.UserGuide = nil
	}

	if errors.Is(err, ErrShell) {
		_, _ = fmt.Fprintln(w, "patrol: ignoring", ErrShell)
		cfg.Shell = ShellZsh
	}

	return cfg, nil
}

// oldKey names the first retired key of the languages section and its replacement, nil for none.
func oldKey(p config.Parser) error {
	if p == nil {
		return nil
	}

	var probe struct {
		Default any `yaml:"default"`
		User    any `yaml:"user"`
		Work    any `yaml:"work"`
		Steward any `yaml:"steward"`
		Team    any `yaml:"team"`
		Guide   any `yaml:"guide"`
	}

	if p.Parse(&probe, "app:languages") == nil {
		var keys []string

		for prefix, v := range map[string]any{keyDefault: probe.Default, keyUser: probe.User, "work": probe.Work, "steward": probe.Steward} {
			if v != nil {
				keys = append(keys, leaves(prefix, v)...)
			}
		}

		if len(keys) > 0 {
			slices.Sort(keys)

			return fmt.Errorf("%w app.languages.%s: %s", ErrOldKey, keys[0], replacement(keys[0]))
		}
	}

	return nil
}

// leaves are the dotted paths of the scalars under prefix; prefix itself for a scalar.
func leaves(prefix string, v any) []string {
	m, ok := v.(map[string]any)
	if !ok {
		return []string{prefix}
	}

	var out []string

	for k, sub := range m {
		out = append(out, leaves(prefix+"."+k, sub)...)
	}

	return out
}
