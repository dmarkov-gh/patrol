package dashboard

import "patrol/internal/features"

// testMan is the built-in manifest the external tests install; the tests only read it.
var testMan *features.Manifest

// UseManifest installs the manifest the internal tests read.
func UseManifest(m *features.Manifest) { testMan = m }
