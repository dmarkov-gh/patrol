package web

import "patrol/internal/features"

// newManifest makes a manifest of the built-in features; the external tests install it.
var newManifest func() *features.Manifest

// testMan is a manifest the tests only read.
var testMan *features.Manifest

// UseManifest installs the factory the internal tests build their manifests with.
func UseManifest(f func() *features.Manifest) { newManifest, testMan = f, f() }
