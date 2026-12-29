package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"patrol/internal/config"
	"patrol/internal/repotest"
	"patrol/internal/session"
)

func TestMain(m *testing.M) {
	if slices.Equal(os.Args[1:], judgeArgs) {
		root, err := os.Getwd()
		if err == nil {
			err = auditJudge(context.Background(), root, config.Load(filepath.Join(root, config.FileName)), "", "", os.Stdin, os.Stdout)
		}

		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}

		os.Exit(0)
	}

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
