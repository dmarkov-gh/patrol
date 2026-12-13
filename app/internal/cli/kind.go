package cli

import (
	"errors"
	"fmt"
	"os"

	"patrol/internal/session"
	"patrol/internal/standby"
)

// KindCmd is `patrol kind start|stop`, the argv a site's kind power names.
type KindCmd struct {
	Action string `arg:"" enum:"start,stop" help:"start: the control-plane node first; stop: it last"`
}

// Run starts or stops the nodes of the kind section's cluster.
func (c *KindCmd) Run(k *Ctx) error {
	if os.Getenv(session.Env) != "" {
		msg := "only the user starts or stops the kind cluster: the page's kind power, or kind in your own terminal"

		return exitError{errors.New(msg), exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	if a.Kind == nil || a.Kind.Cluster == "" {
		return fmt.Errorf("%w: config.yml sets no kind section", standby.ErrUnmanaged)
	}

	units := &standby.Units{Config: a.Standby}

	if c.Action == standby.VerbStart {
		return units.StartKind(k.Context, a.Kind.Cluster)
	}

	return units.StopKind(k.Context, a.Kind.Cluster)
}
