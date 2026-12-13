package version

import (
	"runtime/debug"
	"testing"
)

func TestCommitTime(t *testing.T) {
	t.Parallel()

	got := commitTime([]debug.BuildSetting{{Key: keyRev, Value: "abc"}, {Key: keyTime, Value: "2026-10-25T10:00:00Z"}})
	if got != 1792922400 {
		t.Errorf("commit time %d", got)
	}

	if commitTime([]debug.BuildSetting{{Key: keyTime, Value: "bad"}}) != 0 || commitTime(nil) != 0 {
		t.Error("bad or missing time is not 0")
	}
}
