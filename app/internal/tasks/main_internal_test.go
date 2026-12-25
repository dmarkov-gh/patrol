package tasks

import (
	"os"
	"testing"

	"patrol/internal/repotest"
)

// Keeps the user's git config, and its commit signer, out of the tests.
func TestMain(m *testing.M) {
	for k, v := range map[string]string{
		"GIT_CONFIG_COUNT":    "1",
		"GIT_CONFIG_KEY_0":    "commit.gpgsign",
		"GIT_CONFIG_VALUE_0":  "false",
		"GIT_AUTHOR_NAME":     "t",
		"GIT_COMMITTER_NAME":  "t",
		"GIT_AUTHOR_EMAIL":    "t@t",
		"GIT_COMMITTER_EMAIL": "t@t",
	} {
		if err := os.Setenv(k, v); err != nil {
			panic(err)
		}
	}

	// The origins of the push tests advertise push options, as GitLab does.
	conf, err := os.CreateTemp("", "tasks-gitconfig")
	if err != nil {
		panic(err)
	}

	if _, err = conf.WriteString("[receive]\n\tadvertisePushOptions = true\n"); err != nil {
		panic(err)
	}

	if err = conf.Close(); err != nil {
		panic(err)
	}

	if err = os.Setenv("GIT_CONFIG_GLOBAL", conf.Name()); err != nil {
		panic(err)
	}

	// A test repo under the temp dir never finds a repo above it.
	if err := os.Setenv("GIT_CEILING_DIRECTORIES", os.TempDir()); err != nil {
		panic(err)
	}

	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE"} {
		if err := os.Unsetenv(k); err != nil {
			panic(err)
		}
	}

	code := repotest.Run(m)

	_ = os.Remove(conf.Name())

	os.Exit(code)
}
