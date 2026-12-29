package featurelist

import (
	"encoding/json"
	"fmt"

	"patrol/internal/features"
)

// NeedsJSON is ui/src/api/needs.json: each built-in feature's needs, role needs resolved to providers, class and former
// names. The UI's lint reads the needs, a land the whole row.
func NeedsJSON() ([]byte, error) {
	man, err := Manifest(nil)
	if err != nil {
		return nil, err
	}

	set := man.Builtin()
	rows := make(map[string]features.NeedsRow, len(set))

	for name := range set {
		rows[name] = features.NeedsRow{Needs: append([]string{}, set[name].Needs...), Class: set[name].Class, Was: set[name].Was}
	}

	out, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("needs json: %w", err)
	}

	return append(out, '\n'), nil
}
