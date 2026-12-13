package dashboard

import (
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"sync"

	"go.yaml.in/yaml/v3"

	"patrol/internal/journal"
	"patrol/internal/web"
)

//go:embed playbook.yml
var playbookSource []byte

var errPlaybook = errors.New("playbook")

type (
	playbookFile struct {
		Fixes []playbookEntry `yaml:"fixes"`
	}

	playbookEntry struct {
		Fingerprint string          `yaml:"fingerprint"`
		Note        string          `yaml:"note"`
		How         string          `yaml:"how"`
		Fix         *playbookAction `yaml:"fix"`
	}

	// playbookAction is the action an entry offers: kind check, panel or refresh.
	playbookAction struct {
		Kind string `yaml:"kind"`
		Name string `yaml:"name"`
	}
)

var shippedPlaybook = sync.OnceValue(func() map[string]playbookEntry { //nolint:gochecknoglobals // parsed once
	t, err := parsePlaybook(playbookSource)
	if err != nil {
		panic("dashboard: playbook.yml: " + err.Error())
	}

	return t
})

func parsePlaybook(src []byte) (map[string]playbookEntry, error) {
	var f playbookFile
	if err := yaml.Unmarshal(src, &f); err != nil {
		return nil, fmt.Errorf("%w: %w", errPlaybook, err)
	}

	table := make(map[string]playbookEntry, len(f.Fixes))

	for i := range f.Fixes {
		e := f.Fixes[i]
		if e.Fingerprint == "" {
			return nil, fmt.Errorf("%w: entry %q has no fingerprint", errPlaybook, e.Note)
		}

		if _, dup := table[e.Fingerprint]; dup {
			return nil, fmt.Errorf("%w: fingerprint %s twice", errPlaybook, e.Fingerprint)
		}

		if e.Fix != nil && (e.Fix.Name == "" || !slices.Contains([]string{fixCheck, fixPanel, fixRefresh}, e.Fix.Kind)) {
			return nil, fmt.Errorf("%w: %s: fix is kind check, panel or refresh with a name", errPlaybook, e.Fingerprint)
		}

		table[e.Fingerprint] = e
	}

	return table, nil
}

// playbookFix is the known fix of a problem text, digits masked; kind none when table lacks it. A nil table is the
// shipped playbook.
func playbookFix(table map[string]playbookEntry, text string) web.CauseFix {
	if table == nil {
		table = shippedPlaybook()
	}

	e, ok := table[journal.Fingerprint(text)]
	if !ok {
		return web.CauseFix{Kind: fixNone}
	}

	if e.Fix == nil {
		return web.CauseFix{Kind: fixNone, How: e.How}
	}

	return web.CauseFix{Kind: e.Fix.Kind, Name: e.Fix.Name, How: e.How}
}
