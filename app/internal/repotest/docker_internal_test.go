package repotest

import (
	"errors"
	"fmt"
	"syscall"
	"testing"
)

func TestDockerDecision(t *testing.T) {
	t.Parallel()

	down := errors.New("no docker")
	closed := fmt.Errorf("bind: %w", syscall.EPERM)

	for _, tc := range []struct {
		name       string
		down, bind error
		checks     bool
		skip, fail bool
	}{
		{name: "docker answers"},
		{name: "a sandbox", down: down, bind: closed, skip: true},
		{name: "a sandbox in the checks", down: down, bind: closed, checks: true, fail: true},
		{name: "sockets open", down: down, fail: true},
		{name: "another bind error", down: down, bind: syscall.ENAMETOOLONG, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			skip, err := dockerDecision(tc.down, tc.checks, func() error { return tc.bind })
			if (skip != "") != tc.skip || (err != nil) != tc.fail || tc.fail && !errors.Is(err, down) {
				t.Errorf("skip %q, error %v", skip, err)
			}
		})
	}
}
