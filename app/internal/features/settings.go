package features

import (
	"reflect"
	"strings"

	"patrol/internal/config"
)

// Live says an edit of the row key of the feature's section acts without a reload.
func (m *Manifest) Live(section, key string) bool {
	sec := m.Section(section)
	if sec == nil {
		return false
	}

	root := config.Section{Name: section, Type: reflect.TypeOf(sec).Elem()}.Key()

	return config.Live(&root, key)
}

// Settings are the keys the user edits on the page and an agent may recommend a value of, from every built-in feature's
// section in page order.
func (m *Manifest) Settings() []config.AllowedKey {
	var out []config.AllowedKey

	for _, name := range m.names {
		if sec := m.Section(name); sec != nil {
			out = append(out, SectionSettings(name, sec)...)
		}
	}

	return out
}

// SectionSettings are the Settings of the section sec, a pointer to the struct of the feature name.
func SectionSettings(name string, sec any) []config.AllowedKey {
	blocks := config.Keys(reflect.TypeFor[Common]())
	common := make([]string, len(blocks))

	for i := range blocks {
		common[i] = blocks[i].Name
	}

	var entries []string
	if e, ok := sec.(interface{ SettingEntries() []string }); ok {
		entries = e.SettingEntries()
	}

	out := config.Settable(config.Section{Name: name, Type: reflect.TypeOf(sec).Elem()}, common, entries)

	if z, ok := sec.(interface{ SettingZeros() map[string]string }); ok {
		zeros := z.SettingZeros()

		for i := range out {
			if meaning, ok := zeros[strings.TrimPrefix(out[i].Key, name+".")]; ok {
				out[i].Zero = meaning
			}
		}
	}

	return out
}
