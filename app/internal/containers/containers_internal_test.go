package containers

import (
	"errors"
	"testing"

	"patrol/internal/devkube"
)

func TestUnset(t *testing.T) {
	t.Parallel()

	h := &devkube.Host{}

	if Uses(nil, "/w", []string{"docker-x"}) {
		t.Error("Uses is true without a provider")
	}

	for name, call := range map[string]func() ([]string, error){
		"BuildArgv":   func() ([]string, error) { return BuildArgv(nil, h, "/stub") },
		"RemoveArgv":  func() ([]string, error) { return RemoveArgv(nil, h) },
		"LogsArgv":    func() ([]string, error) { return LogsArgv(nil, h) },
		"InstallArgv": func() ([]string, error) { return InstallArgv(nil, h, "/w") },
		"WatchArgv":   func() ([]string, error) { return WatchArgv(nil, h, "/w") },
	} {
		if argv, err := call(); !errors.Is(err, ErrConfig) || argv != nil {
			t.Errorf("%s: %v, %v, want ErrConfig", name, argv, err)
		}
	}
}
