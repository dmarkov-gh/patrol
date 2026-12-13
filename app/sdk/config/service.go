package config

import "patrol/internal/features"

// Catalog is the manifest of the features and the owners of the tables.
type Catalog interface {
	Manifest() *features.Manifest
	TableOwner(table string) string
}

// Roster is the features with power filled from the docker and kind sections.
type Roster interface {
	Features() map[string]features.Feature
}
