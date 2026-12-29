package preview

import (
	"os"
	"testing"

	"patrol/internal/repotest"
)

func TestMain(m *testing.M) {
	if role := os.Getenv(liveRoleEnv); role != "" {
		os.Exit(playLive(role))
	}

	os.Exit(repotest.Run(m))
}
