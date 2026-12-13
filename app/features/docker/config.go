package docker

import (
	"fmt"
	"reflect"
	"slices"

	"patrol/sdk"
	"patrol/sdk/config"
	"patrol/sdk/standby"
)

// Section is the docker section of config.yml: the common blocks and the docker keys.
type Section struct {
	sdk.Common     `yaml:",inline"`
	standby.Config `yaml:",inline"`
}

// DefaultSection is the section of a site that sets nothing.
func DefaultSection() *Section { return &Section{Config: *standby.DefaultConfig()} }

// WithPower is fs with docker's power from the docker section and kind's cluster from the kind section k, nil if unset.
func WithPower(fs map[string]sdk.Entry, d *standby.Config, k *standby.Kind) map[string]sdk.Entry {
	out := make(map[string]sdk.Entry, len(fs))

	for name := range fs {
		f := fs[name]

		if f.Power != nil {
			pw := *f.Power
			f.Power = &pw
		}

		out[name] = f
	}

	if f, ok := out[Name]; ok && f.Power != nil && d != nil {
		f.Power = d.DockerPower()
		out[Name] = f
	}

	if f, ok := out[sdk.OfRoleIn(out, sdk.RoleCluster)]; ok && f.Power != nil && k != nil {
		f.Power.Cluster = k.Cluster
	}

	return out
}

// NeedChecks refuses a managed docker or kind feature without its ready checks, which end a start; chk is the checks
// in effect, the built-in ones with the site's rows over them.
func NeedChecks(p config.Parser, fs map[string]sdk.Entry, chk *config.Checks) error {
	dsec, derr := config.ReadOptional(p, Name, DefaultSection())
	if derr != nil {
		return nil //nolint:nilerr // the docker section reports its own error
	}

	cluster := sdk.OfRoleIn(fs, sdk.RoleCluster)

	for _, m := range []struct {
		name    string
		managed bool
	}{{Name, dsec.DockerPower().Managed()}, {cluster, fs[cluster].Power.Managed()}} {
		f, ok := fs[m.name]
		if !ok || f.Power == nil || !m.managed {
			continue
		}

		for _, check := range f.Ready {
			if _, ok = (*chk)[check]; !ok {
				return fmt.Errorf("%w: patrol manages %s, so the checks section needs a check named %q", config.ErrChecks, m.name, check)
			}
		}
	}

	return nil
}

// CheckStatus has the built-in docker check run docker.status, unless the site's checks section sets that row.
func CheckStatus(c, builtin *config.Checks, d *standby.Config) {
	k, ok := (*c)[Name]
	if !ok || !reflect.DeepEqual(k, (*builtin)[Name]) {
		return
	}

	k.Run = slices.Clone(d.Status)
	(*c)[Name] = k
}
