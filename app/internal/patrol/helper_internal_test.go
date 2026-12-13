package patrol

import (
	"patrol/internal/featurelist"
	"patrol/internal/features"
)

// testManifest is a new manifest of the built-in features.
func testManifest() *features.Manifest {
	man, err := featurelist.Manifest(nil)
	if err != nil {
		panic(err)
	}

	return man
}
