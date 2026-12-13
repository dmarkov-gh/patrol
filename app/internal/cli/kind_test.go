package cli

import (
	"errors"
	"testing"

	"patrol/internal/app"
	"patrol/internal/session"
	"patrol/internal/standby"
)

func TestKindCmdRefusedInSession(t *testing.T) {
	t.Setenv(session.Env, "item:7:coder:1")

	for _, verb := range []string{"start", "stop"} {
		var ex exitError
		if err := runArgs(t, &app.App{}, "kind", verb); !errors.As(err, &ex) || ex.code != exitUsage {
			t.Errorf("kind %s in a session: %v, want a usage refusal", verb, err)
		}
	}

	t.Setenv(session.Env, "")

	if err := runArgs(t, &app.App{}, "kind", "start"); !errors.Is(err, standby.ErrUnmanaged) {
		t.Errorf("kind start without a kind section: %v", err)
	}

	if err := runArgs(t, &app.App{Kind: &standby.Kind{}}, "kind", "stop"); !errors.Is(err, standby.ErrUnmanaged) {
		t.Errorf("kind stop without a cluster: %v", err)
	}
}
