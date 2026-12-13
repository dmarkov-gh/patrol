// Package featurelist lists the modules of app/features/*, generated.
package featurelist

import (
	"fmt"
	"maps"

	"patrol/internal/features"
)

//go:generate go run ../../cmd/featuregen

// Manifest is a new manifest of the built-in features' rows and config sections; extra adds sections that the
// composition root declares for features whose clients a feature package may not import.
func Manifest(extra map[string]func() any) (*features.Manifest, error) {
	mods := Declarations()

	rows, err := features.RowsOf(mods)
	if err != nil {
		return nil, fmt.Errorf("feature rows: %w", err)
	}

	sections := map[string]func() any{}

	for i := range mods {
		if mods[i].Section != nil {
			sections[mods[i].Name] = mods[i].Section
		}
	}

	maps.Copy(sections, extra)

	return features.NewManifest(rows, sections)
}
