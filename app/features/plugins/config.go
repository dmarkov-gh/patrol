package plugins

import (
	"errors"
	"fmt"
	"maps"
	neturl "net/url"
	"regexp"
	"slices"
	"strings"

	"patrol/sdk"
	"patrol/sdk/config"
)

type (
	// Config is the plugins section.
	Config struct {
		Marketplaces []Marketplace `yaml:"marketplaces" doc:"git clones whose plugin versions the plugins job tracks in every profile"`
	}

	// Marketplace is a plugin marketplace.
	Marketplace struct {
		Name string `yaml:"name" doc:"the clone's directory"`
		URL  string `yaml:"url"  doc:"the git source a profile without a clone adds it from"`
		Ref  string `yaml:"ref"  doc:"the branch or tag there; empty is the remote HEAD"`
	}
)

// ErrConfig is a plugins section the module refuses.
var ErrConfig = errors.New("plugins config")

var (
	marketplaceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	errMarketName   = errors.New("needs a name of letters, digits, '.', '_' and '-'")
	errMarketURL    = errors.New("needs a git url without spaces, '#' or a leading '-'")
	errMarketRef    = errors.New("ref takes no spaces, '#' or a leading '-'")
)

// Section is the plugins section of config.yml: the common blocks and the marketplaces.
type Section struct {
	sdk.Common `yaml:",inline"`
	Config     `yaml:",inline"`
}

// ReadConfig reads the plugins section of p, which a site without one leaves empty.
func ReadConfig(p config.Parser) (*Config, error) {
	sec, err := config.ReadOptional(p, Name, &Section{})
	if err != nil {
		return nil, err
	}

	return &sec.Config, nil
}

// Validate refuses a marketplace list the script cannot work from: its values reach a path and claude's argument.
func (c *Config) Validate() error {
	seen := map[string]bool{}

	for i, m := range c.Marketplaces {
		switch {
		case !marketplaceName.MatchString(m.Name):
			return fmt.Errorf("%w: plugins.marketplaces[%d] %q: %w", ErrConfig, i, m.Name, errMarketName)
		case m.URL == "" || badSourcePart(m.URL):
			return fmt.Errorf("%w: plugins.marketplaces[%d] %q: %w", ErrConfig, i, m.Name, errMarketURL)
		case m.Ref != "" && badSourcePart(m.Ref):
			return fmt.Errorf("%w: plugins.marketplaces[%d] %q: %w", ErrConfig, i, m.Name, errMarketRef)
		case seen[m.Name]:
			return fmt.Errorf("%w: plugins.marketplaces: %q is listed twice", ErrConfig, m.Name)
		}

		seen[m.Name] = true
	}

	return nil
}

// scriptArgs are the arguments of scripts/marketplace for mode: the name, mode, url and, when set, ref.
func (m Marketplace) scriptArgs(mode string) []string {
	args := []string{m.Name, mode, m.URL}
	if m.Ref != "" {
		args = append(args, m.Ref)
	}

	return args
}

func badSourcePart(s string) bool {
	return strings.HasPrefix(s, "-") || strings.ContainsAny(s, "# \t\r\n")
}

// WithChecks is fs with each tcp check on a marketplace's host in plugins' live checks, or its owner in its needs.
func WithChecks(fs map[string]sdk.Entry, c *Config, cs config.Checks) map[string]sdk.Entry {
	out := maps.Clone(fs)

	f, ok := out[Name]
	if !ok {
		return out
	}

	hosts := marketplaceHosts(c)
	live, needs := slices.Clone(f.Live), slices.Clone(f.Needs)

	for _, name := range slices.Sorted(maps.Keys(cs)) {
		host, _, _ := strings.Cut(cs[name].Target, ":")
		if cs[name].Type != sdk.CheckTypeTCP || !hosts[strings.ToLower(host)] || slices.Contains(live, name) || slices.Contains(f.Ready, name) {
			continue
		}

		switch owner := checkOwner(fs, name); {
		case owner == "":
			live = append(live, name)
		case !slices.Contains(needs, owner):
			needs = append(needs, owner)
		}
	}

	f.Live, f.Needs = live, needs
	out[Name] = f

	return out
}

// marketplaceHosts are the lowercased hosts of the marketplaces' urls.
func marketplaceHosts(c *Config) map[string]bool {
	hosts := map[string]bool{}

	for _, m := range c.Marketplaces {
		if h := marketplaceHost(m.URL); h != "" {
			hosts[strings.ToLower(h)] = true
		}
	}

	return hosts
}

// checkOwner is the first feature by name, plugins aside, that lists the check in live or ready, "" for none.
func checkOwner(fs map[string]sdk.Entry, check string) string {
	for _, name := range slices.Sorted(maps.Keys(fs)) {
		if name == Name {
			continue
		}

		if f := fs[name]; slices.Contains(f.Live, check) || slices.Contains(f.Ready, check) {
			return name
		}
	}

	return ""
}

// marketplaceHost is the host of an https or ssh url or of the scp form [user@]host:path, empty when there is none.
func marketplaceHost(src string) string {
	if strings.Contains(src, "://") {
		u, err := neturl.Parse(src)
		if err != nil {
			return ""
		}

		return u.Hostname()
	}

	host, _, ok := strings.Cut(src, ":")
	if !ok || strings.Contains(host, "/") {
		return ""
	}

	return host[strings.LastIndex(host, "@")+1:]
}
