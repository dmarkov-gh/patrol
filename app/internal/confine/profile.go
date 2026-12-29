package confine

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// rules are a run's rights with every path real.
type rules struct {
	deny, expr, read, write, lock []string
	listen, dial                  []int
	registry, watch               bool
}

const maxPort = 65535

var errPort = errors.New("not a port")

// base takes back what system.sb and a version 1 default leave open. Another process's argv and env read while either
// process-info* or the kern.procargs sysctls are allowed.
const base = `(version 1)
(deny default)
(import "system.sb")
(deny mach-lookup (xpc-service-name-prefix ""))
(deny network*)
(deny process-info* nvram*)
(allow process-exec* process-fork file-map-executable)
(allow signal process-info* (target same-sandbox))
(allow sysctl-read)
(deny sysctl-read (sysctl-name-prefix "kern.procargs"))
(allow file-read*)
`

// profile is the sandbox profile of rs; of two rules that match, the later wins.
func (rs *rules) profile() (string, error) {
	var b strings.Builder

	b.WriteString(base)

	list(&b, "deny file-read*", "subpath", rs.deny)
	list(&b, "deny file-read*", "regex", rs.expr)
	b.WriteString("(allow file-read-metadata)\n")
	list(&b, "allow file-read*", "literal", rs.read)

	list(&b, "allow file-write*", "subpath", rs.write)
	list(&b, "deny file-write*", "subpath", rs.lock)
	// A second name of a denied file would open it.
	b.WriteString("(deny file-link)\n")

	for _, p := range rs.listen {
		if err := port(&b, p, "network-bind", "local"); err != nil {
			return "", err
		}

		if err := port(&b, p, "network-inbound", "local"); err != nil {
			return "", err
		}
	}

	for _, p := range rs.dial {
		if err := port(&b, p, "network-outbound", "remote"); err != nil {
			return "", err
		}
	}

	if rs.registry {
		b.WriteString("(allow network-outbound (remote tcp \"*:443\") (literal \"/private/var/run/mDNSResponder\"))\n")
	}

	if rs.watch {
		b.WriteString("(allow mach-lookup (global-name \"com.apple.FSEvents\"))\n")
	}

	return b.String(), nil
}

// list writes one rule of action over values, each under filter; none writes nothing, as a rule without a filter
// matches everything.
func list(b *strings.Builder, action, filter string, values []string) {
	if len(values) == 0 {
		return
	}

	b.WriteString("(" + action)

	for _, v := range values {
		b.WriteString("\n  (" + filter + " " + quote(v) + ")")
	}

	b.WriteString(")\n")
}

// port allows action on p of localhost, the narrowest host the profile language has; a bind to it may be of the wildcard
// address too.
func port(b *strings.Builder, p int, action, side string) error {
	if p <= 0 || p > maxPort {
		return fmt.Errorf("%d: %w", p, errPort)
	}

	b.WriteString("(allow " + action + " (" + side + " ip " + quote("localhost:"+strconv.Itoa(p)) + "))\n")

	return nil
}

// quote is s as a string of the profile language.
func quote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
