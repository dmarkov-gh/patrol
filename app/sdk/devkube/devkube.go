// Package devkube is the devkube service a feature reads the local cluster's config and copies through.
package devkube

import (
	"io"
	"time"

	"patrol/internal/devkube"
)

// Config is the devkube section of the config.
type Config = devkube.Config

// DefaultConfig is the devkube section's defaults.
func DefaultConfig() *Config { return devkube.DefaultConfig() }

// StaleCopies lists the copies in dir older than after.
func StaleCopies(dir string, after time.Duration) []string { return devkube.StaleCopies(dir, after) }

// CopyHeld says a build holds the copy at path.
func CopyHeld(path string) bool { return devkube.CopyHeld(path) }

// SweepCopies deletes the copies in dir older than after and reports to w.
func SweepCopies(dir string, after time.Duration, w io.Writer) { devkube.SweepCopies(dir, after, w) }
