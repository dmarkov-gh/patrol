// Package db answers `patrol db`: one read-only SQL query on a configured Postgres target, journaled in db_query.
package db

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"patrol/internal/secret"
)

// The values of direct.tls.
const (
	TLSVerify  = "verify"
	TLSRequire = "require"
	TLSOff     = "off"
)

const (
	defaultPort = 5432
	maxPort     = 65535
	maxRows     = 10000
	maxBytes    = 2 << 20
	maxTimeout  = 10 * time.Minute
	maxKeep     = 12 * time.Hour

	placeholder = "{name}"

	fieldUser     = "user"
	fieldPassword = "password"
	fieldDatabase = "database"
	fieldHost     = "host"
	fieldPort     = "port"
)

var (
	errTarget = errors.New("refused")

	nameShape = regexp.MustCompile(`^[a-z0-9-]+$`)
	braced    = regexp.MustCompile(`\{[\w-]+\}`)
)

type (
	// Value is a literal, or an argv whose output is the value.
	Value struct {
		Literal string
		Argv    []string
	}

	// Secret is a Value whose literal is never shown.
	Secret struct{ Value }

	// Pod is a pod reached through kubectl port-forward.
	Pod struct {
		Context   string `yaml:"context"`
		Namespace string `yaml:"namespace"`
		Selector  string `yaml:"selector"`
		Port      int    `yaml:"port"`
	}

	// SSH is a host reached through an SSH bastion.
	SSH struct {
		Bastion string `yaml:"bastion"`
	}

	// Direct is a host reached with no tunnel.
	Direct struct {
		TLS string `yaml:"tls"`
	}

	// Target is one Postgres database and the way to it.
	Target struct {
		Pod    *Pod    `yaml:"pod,omitempty"    doc:"reach a pod by kubectl port-forward: context, namespace, selector and port, 5432 by default"`
		SSH    *SSH    `yaml:"ssh,omitempty"    doc:"reach host and port through an SSH bastion"`
		Direct *Direct `yaml:"direct,omitempty" doc:"reach host and port with no tunnel; tls is verify, require or off"`

		User     Value  `yaml:"user"           doc:"the user, a literal or an argv printing it"`
		Password Secret `yaml:"password"       doc:"the password, a literal or an argv printing it"`
		Host     Value  `yaml:"host,omitempty" doc:"the host, a literal or an argv printing it; not for a pod"`
		Port     Value  `yaml:"port,omitempty" doc:"the port, a literal or an argv printing it; not for a pod"`
		Database Value  `yaml:"database"       doc:"the database, a literal or an argv printing it"`

		SearchPath string        `yaml:"search_path,omitempty" doc:"the search_path of the session"`
		Rows       int           `yaml:"rows,omitempty"        doc:"the target's own rows"`
		Bytes      int64         `yaml:"bytes,omitempty"       doc:"the target's own bytes"`
		Timeout    time.Duration `yaml:"timeout,omitempty"     doc:"the target's own timeout"`
		Keep       time.Duration `yaml:"keep,omitempty"        doc:"the target's own keep"`
	}

	// Config is the targets by name and the limits of one without its own; Keep is how long credentials and tunnel stay
	// open, counted from the credential read, 0 for one query.
	Config struct {
		Targets map[string]Target
		Rows    int
		Bytes   int64
		Timeout time.Duration
		Keep    time.Duration
	}
)

// UnmarshalYAML reads a scalar as the literal and a list as the argv; its errors never quote the value.
func (v *Value) UnmarshalYAML(n *yaml.Node) error {
	*v = Value{}

	if n.Kind == yaml.ScalarNode {
		v.Literal = n.Value

		return nil
	}

	if n.Kind != yaml.SequenceNode {
		return fmt.Errorf("line %d: %w: want a literal or an argv", n.Line, errTarget)
	}

	for _, c := range n.Content {
		if c.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: %w: an argv is a list of strings", n.Line, errTarget)
		}

		v.Argv = append(v.Argv, c.Value)
	}

	return nil
}

// MarshalYAML is the form UnmarshalYAML reads.
func (v Value) MarshalYAML() (any, error) {
	if len(v.Argv) > 0 {
		return v.Argv, nil
	}

	return v.Literal, nil
}

// IsZero says neither form is set.
func (v Value) IsZero() bool { return v.Literal == "" && len(v.Argv) == 0 }

// MarshalYAML hides a literal.
func (s Secret) MarshalYAML() (any, error) {
	if s.Literal != "" {
		return secret.Redacted, nil
	}

	return s.Value.MarshalYAML()
}

// Validate refuses a limit out of bounds and the first target, by name, that names no way or an incomplete one.
func (c *Config) Validate() error {
	if err := limits(c.Rows, c.Bytes, c.Timeout, c.Keep); err != nil {
		return fmt.Errorf("db: %w", err)
	}

	for _, name := range slices.Sorted(maps.Keys(c.Targets)) {
		if !nameShape.MatchString(name) {
			return fmt.Errorf("db.targets: %w: %q: want a name of a-z, 0-9 and -", errTarget, name)
		}

		if slices.Contains([]string{OpList, OpCancel, "query"}, name) {
			return fmt.Errorf("db.targets: %w: %q is a command of patrol db", errTarget, name)
		}

		t := c.Targets[name]

		err := t.validate()
		if err == nil {
			err = t.placeholders()
		}

		if err == nil {
			err = limits(cmp.Or(t.Rows, 1), cmp.Or(t.Bytes, 1), cmp.Or(t.Timeout, time.Second), t.Keep)
		}

		if err != nil {
			return fmt.Errorf("db.targets.%s: %w", name, err)
		}
	}

	return nil
}

func limits(rows int, bytes int64, timeout, keep time.Duration) error {
	switch {
	case rows < 1 || rows > maxRows:
		return fmt.Errorf("%w: rows %d: want 1-%d", errTarget, rows, maxRows)
	case bytes < 1 || bytes > maxBytes:
		return fmt.Errorf("%w: bytes %d: want 1-%d", errTarget, bytes, maxBytes)
	case timeout < time.Second || timeout > maxTimeout:
		return fmt.Errorf("%w: timeout %s: want 1s-%s", errTarget, timeout, maxTimeout)
	case keep < 0 || keep > maxKeep:
		return fmt.Errorf("%w: keep %s: want 0-%s", errTarget, keep, maxKeep)
	}

	return nil
}

func (t *Target) validate() error {
	ways := 0

	for _, set := range []bool{t.Pod != nil, t.SSH != nil, t.Direct != nil} {
		if set {
			ways++
		}
	}

	if ways != 1 {
		return fmt.Errorf("%w: want exactly one of pod, ssh and direct", errTarget)
	}

	for _, f := range []struct {
		name string
		v    Value
	}{{fieldUser, t.User}, {fieldPassword, t.Password.Value}, {fieldDatabase, t.Database}} {
		if f.v.IsZero() {
			return fmt.Errorf("%w: %s is missing", errTarget, f.name)
		}
	}

	if t.Pod != nil {
		return t.validatePod()
	}

	if t.Host.IsZero() || t.Port.IsZero() {
		return fmt.Errorf("%w: ssh and direct need host and port", errTarget)
	}

	if t.Port.Literal != "" {
		if _, err := portOf(t.Port.Literal); err != nil {
			return err
		}
	}

	if t.Host.Literal != "" && !plainHost(t.Host.Literal) {
		return fmt.Errorf("%w: host is no host name", errTarget)
	}

	if t.SSH != nil && !plainArg(t.SSH.Bastion) {
		return fmt.Errorf("%w: ssh.bastion %q: want HOST or USER@HOST", errTarget, t.SSH.Bastion)
	}

	if t.Direct != nil && !slices.Contains([]string{"", TLSVerify, TLSRequire, TLSOff}, t.Direct.TLS) {
		return fmt.Errorf("%w: direct.tls %q: want %s, %s or %s", errTarget, t.Direct.TLS, TLSVerify, TLSRequire, TLSOff)
	}

	return nil
}

// placeholders refuses a {word} that is not {name}, but in a literal password, which may hold any text.
func (t *Target) placeholders() error {
	type field struct {
		name  string
		texts []string
	}

	texts := func(v Value) []string { return append([]string{v.Literal}, v.Argv...) }

	fields := []field{{fieldUser, texts(t.User)}, {fieldPassword, t.Password.Argv}, {fieldHost, texts(t.Host)}, {fieldPort, texts(t.Port)},
		{fieldDatabase, texts(t.Database)}, {"search_path", []string{t.SearchPath}}}

	if p := t.Pod; p != nil {
		fields = append(fields, field{"pod.context", []string{p.Context}}, field{"pod.namespace", []string{p.Namespace}},
			field{"pod.selector", []string{p.Selector}})
	}

	if t.SSH != nil {
		fields = append(fields, field{"ssh.bastion", []string{t.SSH.Bastion}})
	}

	for _, f := range fields {
		for _, s := range braced.FindAllString(strings.Join(f.texts, "\n"), -1) {
			if s != placeholder {
				return fmt.Errorf("%w: %s holds an unknown placeholder; the only one is %s", errTarget, f.name, placeholder)
			}
		}
	}

	return nil
}

func (t *Target) validatePod() error {
	p := t.Pod

	if !t.Host.IsZero() || !t.Port.IsZero() {
		return fmt.Errorf("%w: a pod takes no host and port; its port is pod.port", errTarget)
	}

	if !plainArg(p.Context) || !plainArg(p.Namespace) || !plainArg(p.Selector) {
		return fmt.Errorf("%w: pod needs context, namespace and selector", errTarget)
	}

	if p.Port < 0 || p.Port > maxPort {
		return fmt.Errorf("%w: pod.port %d: want 1-%d", errTarget, p.Port, maxPort)
	}

	return nil
}

func plainArg(s string) bool {
	return s != "" && !strings.HasPrefix(s, "-") && !strings.ContainsAny(s, " \t\r\n")
}

// plainHost refuses what pgconn or ssh reads as a socket path or a list of hosts.
func plainHost(s string) bool { return plainArg(s) && !strings.ContainsAny(s, "/,") }

func portOf(s string) (uint16, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > maxPort {
		return 0, fmt.Errorf("%w: port: want 1-%d", errTarget, maxPort)
	}

	return uint16(n), nil
}

// find is the target spec names, TARGET or TARGET/NAME, with NAME in place of {name} and its limits filled.
func (c *Config) find(spec string) (*Target, error) {
	name, fill, named := strings.Cut(spec, "/")

	t, ok := c.Targets[name]
	if !ok {
		return nil, fmt.Errorf("%w: no such target; config.yml names %s", errTarget,
			strings.Join(slices.Sorted(maps.Keys(c.Targets)), ", "))
	}

	t.Rows, t.Bytes, t.Timeout = cmp.Or(t.Rows, c.Rows), cmp.Or(t.Bytes, c.Bytes), cmp.Or(t.Timeout, c.Timeout)
	t.Keep = cmp.Or(t.Keep, c.Keep)

	holds := false

	t.replace(func(s string) string {
		holds = holds || strings.Contains(s, placeholder)

		return s
	})

	switch {
	case holds && !named:
		return nil, fmt.Errorf("%w: target %s takes a name: %s/NAME", errTarget, name, name)
	case !holds && named:
		return nil, fmt.Errorf("%w: target %s takes no name", errTarget, name)
	case named && !nameShape.MatchString(fill):
		return nil, fmt.Errorf("%w: the NAME of %s/NAME takes a-z, 0-9 and - only", errTarget, name)
	case named:
		t.replace(func(s string) string { return strings.ReplaceAll(s, placeholder, fill) })
	}

	return &t, nil
}

// replace puts fn's text in place of every text of t, on copies of what t shares with the config.
func (t *Target) replace(fn func(string) string) {
	if t.Pod != nil {
		p := *t.Pod
		p.Context, p.Namespace, p.Selector = fn(p.Context), fn(p.Namespace), fn(p.Selector)
		t.Pod = &p
	}

	if t.SSH != nil {
		t.SSH = &SSH{Bastion: fn(t.SSH.Bastion)}
	}

	for _, v := range []*Value{&t.User, &t.Password.Value, &t.Host, &t.Port, &t.Database} {
		v.Literal = fn(v.Literal)
		v.Argv = slices.Clone(v.Argv)

		for i := range v.Argv {
			v.Argv[i] = fn(v.Argv[i])
		}
	}

	t.SearchPath = fn(t.SearchPath)
}
