package version

import (
	"debug/buildinfo"
	"fmt"
	"runtime/debug"
	"time"
)

const (
	devVersion = "dev"
	shortRev   = 7
	keyRev     = "vcs.revision"
	keyDirty   = "vcs.modified"
	keyTime    = "vcs.time"
	valTrue    = "true"
)

// String is the build's commit and time, `+` when the tree had uncommitted changes; "dev" without VCS info.
func String() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return devVersion
	}

	rev, at, dirty := "", "", ""

	for _, s := range info.Settings {
		switch s.Key {
		case keyRev:
			rev = s.Value[:min(len(s.Value), shortRev)]
		case keyTime:
			if t, err := time.Parse(time.RFC3339, s.Value); err == nil {
				at = t.Local().Format("01-02 15:04") //nolint:gosmopolitan // build time shown in the user's zone
			}
		case keyDirty:
			if s.Value == valTrue {
				dirty = "+"
			}
		}
	}

	if rev == "" {
		return devVersion
	}

	return rev + dirty + " " + at
}

// Base is the build's full commit and whether the tree had uncommitted changes; "" without VCS info.
func Base() (rev string, dirty bool) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "", false
	}

	for _, s := range info.Settings {
		switch s.Key {
		case keyRev:
			rev = s.Value
		case keyDirty:
			dirty = s.Value == valTrue
		}
	}

	return rev, dirty
}

// FileBase is the full commit of the Go binary at path; "" without VCS info.
func FileBase(path string) (string, error) {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("build info of %s: %w", path, err)
	}

	for _, s := range info.Settings {
		if s.Key == keyRev {
			return s.Value, nil
		}
	}

	return "", nil
}

// BuiltAt is the build's commit time in unix seconds; 0 without VCS info.
func BuiltAt() int64 {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return 0
	}

	return commitTime(info.Settings)
}

func commitTime(settings []debug.BuildSetting) int64 {
	for _, s := range settings {
		if s.Key != keyTime {
			continue
		}

		if t, err := time.Parse(time.RFC3339, s.Value); err == nil {
			return t.Unix()
		}
	}

	return 0
}
