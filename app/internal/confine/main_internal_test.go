package confine

import (
	"os"
	"testing"

	"patrol/internal/repotest"
)

func TestMain(m *testing.M) {
	if ops := os.Getenv(probeEnv); ops != "" {
		os.Exit(probe(ops))
	}

	os.Exit(repotest.Run(m))
}
