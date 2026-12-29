// Package settingrowstest is the fake settings the tests of settingrows and patrol share.
package settingrowstest

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"patrol/internal/config"
	"patrol/internal/web"
)

// Fake converts to settingrows.SettingReads.
type Fake struct {
	View   func(data []byte) (*web.ConfigView, error)
	Secret func(key string) bool
	Mask   func(data []byte) ([]byte, error)
}

// Reads are the settings of a build whose issues section has the keys of defaults; token is a secret.
func Reads(defaults map[string]string) Fake {
	return Fake{
		Secret: func(key string) bool { return key == "issues.token" },
		Mask: func(data []byte) ([]byte, error) {
			return []byte(strings.NewReplacer("hush", "masked", "whisper", "masked").Replace(string(data))), nil
		},
		View: func(data []byte) (*web.ConfigView, error) {
			var doc struct {
				Issues map[string]string `yaml:"issues"`
			}

			if err := yaml.Unmarshal(data, &doc); err != nil {
				return nil, fmt.Errorf("settings: %w", err)
			}

			for key := range doc.Issues {
				if _, ok := defaults[key]; !ok {
					return nil, fmt.Errorf("%w issues.%s", config.ErrUnknownKey, key)
				}
			}

			sec := web.ConfigSection{Name: "issues"}

			for _, key := range slices.Sorted(maps.Keys(defaults)) {
				value, set := doc.Issues[key]
				if !set {
					value = defaults[key]
				}

				if key == "token" && value != "" {
					value = "<redacted>"
				}

				sec.Rows = append(sec.Rows, web.ConfigRow{Key: key, Value: value, Set: set, Builtin: defaults[key], Doc: key + " doc"})
			}

			return &web.ConfigView{Sections: []web.ConfigSection{sec}}, nil
		},
	}
}

// ChangedRows are rows as `key was>value` with their marks.
func ChangedRows(c *web.ProposalChanges) []string {
	out := make([]string, 0, len(c.Rows))

	for i := range c.Rows {
		r := &c.Rows[i]
		text := r.Key + " " + r.Was + ">" + r.Value

		if r.New {
			text += " new"
		}

		if r.Gone {
			text += " gone"
		}

		if r.Pending {
			text += " waits"
		}

		out = append(out, text)
	}

	return out
}
