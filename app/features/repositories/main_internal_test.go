package repositories

import (
	"os"
	"testing"

	"patrol/internal/repotest"
)

func TestMain(m *testing.M) { os.Exit(repotest.Run(m)) }
