package cli

import (
	"fmt"
	"os"
	"testing"

	"patrol/internal/repotest"
	"patrol/internal/session"
)

func TestMain(m *testing.M) {
	if err := hermetic(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	os.Exit(repotest.Run(m))
}

// hermetic sets the process state parallel tests share: no session, no global git config.
func hermetic() error {
	if err := os.Unsetenv(session.Env); err != nil {
		return fmt.Errorf("unset the session: %w", err)
	}

	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL": os.DevNull,
		"GIT_AUTHOR_NAME":   "t", "GIT_AUTHOR_EMAIL": "t@t",
		"GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@t",
	} {
		if err := os.Setenv(k, v); err != nil {
			return fmt.Errorf("git env: %w", err)
		}
	}

	return nil
}
