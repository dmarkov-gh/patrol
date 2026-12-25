package lane

import (
	"fmt"
	"os"
	"testing"

	"patrol/internal/repotest"
	"patrol/internal/session"
)

func TestMain(m *testing.M) {
	if err := os.Unsetenv(session.Env); err != nil {
		fmt.Fprintln(os.Stderr, "unset the session:", err)
		os.Exit(1)
	}

	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull,
		"GIT_AUTHOR_NAME":   "t", "GIT_AUTHOR_EMAIL": "t@t",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t",
	} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "git env:", err)
			os.Exit(1)
		}
	}

	os.Exit(repotest.Run(m))
}
