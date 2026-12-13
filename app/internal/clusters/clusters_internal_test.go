package clusters

import (
	"errors"
	"testing"
)

func TestUnset(t *testing.T) {
	t.Parallel()

	if _, err := Name(nil, []string{"kind-dev"}); !errors.Is(err, ErrConfig) {
		t.Errorf("Name: %v, want ErrConfig", err)
	}

	if _, err := LoadArgv(nil, "img:v1", "dev"); !errors.Is(err, ErrConfig) {
		t.Errorf("LoadArgv: %v, want ErrConfig", err)
	}
}
