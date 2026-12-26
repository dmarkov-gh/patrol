package features

import (
	"reflect"
	"slices"
	"strings"

	"patrol/internal/config"
)

// Live says an edit of the row key of the feature's section acts without a reload.
func (m *Manifest) Live(section, key string) bool {
	sec := m.Section(section)
	if sec == nil {
		return false
	}

	return config.Live(config.Section{Name: section, Type: reflect.TypeOf(sec).Elem()}.Key(), key)
}

// LiveSettings are the keys of Settings an edit of which acts without a reload: those the user edits on the page.
func (m *Manifest) LiveSettings() []config.AllowedKey {
	return slices.DeleteFunc(m.Settings(), func(k config.AllowedKey) bool {
		return !m.Live(k.Feature, strings.TrimPrefix(k.Key, k.Feature+"."))
	})
}

// Settings are the keys an agent may recommend a value of, from every built-in feature's section in page order.
func (m *Manifest) Settings() []config.AllowedKey {
	blocks := config.Keys(reflect.TypeFor[Common]())
	common := make([]string, len(blocks))

	for i := range blocks {
		common[i] = blocks[i].Name
	}

	var out []config.AllowedKey

	for _, name := range m.names {
		sec := m.Section(name)
		if sec == nil {
			continue
		}

		var entries []string
		if e, ok := sec.(interface{ SettingEntries() []string }); ok {
			entries = e.SettingEntries()
		}

		s := config.Section{Name: name, Type: reflect.TypeOf(sec).Elem()}
		out = append(out, config.Settable(s, common, entries)...)
	}

	return out
}
