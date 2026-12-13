package featurelist

import (
	"encoding/json"
	"fmt"
)

// NeedsJSON is ui/src/api/needs.json: each built-in feature's needs, role needs resolved to providers.
func NeedsJSON() ([]byte, error) {
	needs := map[string][]string{}

	man, err := Manifest(nil)
	if err != nil {
		return nil, err
	}

	set := man.Builtin()
	for name := range set {
		needs[name] = append([]string{}, set[name].Needs...)
	}

	out, err := json.MarshalIndent(needs, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("needs json: %w", err)
	}

	return append(out, '\n'), nil
}
