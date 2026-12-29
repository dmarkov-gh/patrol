// Package remote is the page's entry points for a phone, the one behind `tailscale serve` and the LAN one: their guards,
// the pairing, devices and passkeys, the refusal event and the gate's names; and the LAN certificate with its phone check.
package remote

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"patrol/internal/journal"
	"patrol/internal/textcut"
)

// The journal kinds of the remote feature.
const (
	KindUp      = "remote.up"
	KindDown    = "remote.down"
	KindRefused = "remote.refused"
	KindPair    = "remote.pair"
	KindClaim   = "remote.claim"
	KindPaired  = "remote.paired"
	KindPairEnd = "remote.pair-end"
	KindForgot  = "remote.forgot"
	KindAct     = "remote.act"
	KindPasskey = "remote.passkey"
	// KindPush is a phone's notifications turned on, switched or dropped, or one sent or failed.
	KindPush = "remote.push"
	// KindLANCheck is one step of a phone check.
	KindLANCheck = "remote.lan-check"
	// KindLANUp and KindLANDown are the LAN entry's port opening and closing.
	KindLANUp   = "remote.lan-up"
	KindLANDown = "remote.lan-down"
)

// The reasons a phone's request is refused.
const (
	RefusedHost       = "foreign host"
	RefusedOrigin     = "foreign origin"
	RefusedProto      = "not https"
	RefusedLogin      = "no login"
	RefusedFunnel     = "funnel"
	RefusedPaired     = "not paired"
	RefusedRevoked    = "revoked"
	RefusedExpired    = "expired"
	RefusedIdle       = "idle"
	RefusedOtherLogin = "other login"
	RefusedStore      = "device store failed"
	RefusedKey        = "pairing key refused"
	RefusedKind       = "wrong device kind"
	RefusedAction     = "action not allowed"
	RefusedLimit      = "too many actions"
	RefusedNoPasskey  = "no passkey"
	RefusedPasskey    = "passkey refused"
	RefusedTransport  = "other transport"
	RefusedAddress    = "foreign address"
	RefusedOwn        = "this Mac's own address"
	RefusedTLS        = "tls handshake failed"
)

// The kinds of a device: a phone paired to one of the entries, a desktop browser admitted by a key URL on loopback.
const (
	DevicePhone   = "phone"
	DeviceDesktop = "desktop"
)

const (
	// maxHeaders and maxValue bound what a refusal records of the headers any caller picks.
	maxHeaders = 16
	maxValue   = 256
)

// TransportName names how a phone reaches the page.
type TransportName string

// TransportServe is `tailscale serve` and TransportLAN patrol's own port on the home network.
const (
	TransportServe TransportName = "serve"
	TransportLAN   TransportName = "lan"
)

// Transport is one way a phone reaches the page: the host, with its port unless 443, of its page, how long its
// devices live and live unused, and who a request comes from. Its zero value admits nobody.
type Transport struct {
	Name       TransportName
	Host       string
	Life, Idle time.Duration
	// NoLogin says Identity names no login.
	NoLogin  bool
	Identity func(r *http.Request) (login, node string)
}

// Caller is the login and node r comes from, empty without an Identity.
func (t *Transport) Caller(r *http.Request) (login, node string) {
	if t.Identity == nil {
		return "", ""
	}

	return t.Identity(r)
}

// ServeTransport is the transport of serve forwarding host, whose headers name the login and the node.
func ServeTransport(host string) Transport {
	return Transport{Name: TransportServe, Host: normal(host), Life: DeviceLife, Idle: DeviceIdle,
		Identity: func(r *http.Request) (login, node string) {
			node, _, _ = strings.Cut(r.Header.Get("X-Forwarded-For"), ",")

			return r.Header.Get("Tailscale-User-Login"), strings.TrimSpace(node)
		}}
}

// Refuse is the reason a request on the tailnet entry is refused.
type Refuse func(r *http.Request) string

// ServeRefusal refuses what serve did not forward for host: a foreign Host, a foreign Origin on a write, no https, no
// login or a Funnel request; "" passes. The headers are only a cross-check: a local process forges them.
func ServeRefusal(host string) Refuse {
	host = normal(host)

	return func(r *http.Request) string {
		switch {
		case !strings.EqualFold(r.Host, host) && !strings.EqualFold(r.Host, host+":443"):
			return RefusedHost
		case r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Origin") != "https://"+host:
			return RefusedOrigin
		case r.Header.Get("X-Forwarded-Proto") != schemeHTTPS:
			return RefusedProto
		case r.Header.Get("Tailscale-User-Login") == "":
			return RefusedLogin
		case len(r.Header.Values("Tailscale-Funnel-Request")) > 0:
			return RefusedFunnel
		}

		return ""
	}
}

// RefusedEvent is the event of r refused for reason, naming its Host, Origin and X-Forwarded-* and Tailscale-* headers.
func RefusedEvent(r *http.Request, reason string) *journal.Event {
	host := textcut.Cut(r.Host, maxValue)

	return &journal.Event{
		Kind: KindRefused, Actor: "patrol", Text: fmt.Sprintf("refused a tailnet request for %s: %s", host, reason),
		Payload: journal.JSON(map[string]any{
			"host": host, "origin": textcut.Cut(r.Header.Get("Origin"), maxValue),
			"path": textcut.Cut(r.URL.Path, maxValue), keyReason: reason,
			"headers": serveHeaders(r.Header),
		}),
	}
}

// ActEvent is the event of what the user did from d; id is a page command's, whose `act.*` event says how it ended.
func ActEvent(d *Device, action, target, outcome, id string) *journal.Event {
	from := "from a phone: "
	if d.Transport == TransportLAN {
		from = "from a phone on the LAN: "
	}

	return &journal.Event{
		Kind: KindAct, Actor: actorUser, Text: strings.TrimSpace(from + action + " " + target),
		Payload: journal.JSON(map[string]any{keyAction: action, "target": target, "outcome": outcome, keyID: id,
			"device": d.ID, keyLogin: d.Login, keyNode: d.Node, keyTransport: d.Transport}),
	}
}

// serveHeaders are the X-Forwarded-* and Tailscale-* headers of h, `_` read as `-`, at most maxHeaders of them.
func serveHeaders(h http.Header) map[string]string {
	names := make([]string, 0, len(h))

	for k := range h {
		n := strings.ToLower(strings.ReplaceAll(k, "_", "-"))
		if strings.HasPrefix(n, "x-forwarded-") || strings.HasPrefix(n, "tailscale-") {
			names = append(names, k)
		}
	}

	slices.Sort(names)

	out := map[string]string{}

	for _, k := range names[:min(len(names), maxHeaders)] {
		out[textcut.Cut(k, maxValue)] = textcut.Cut(strings.Join(h[k], ", "), maxValue)
	}

	return out
}

func normal(host string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
}

// GateNames are the names a session call may not reach an entry by: host and its first label.
func GateNames(host string) []string {
	host = normal(host)
	if host == "" {
		return nil
	}

	short, _, _ := strings.Cut(host, ".")
	if short == host {
		return []string{host}
	}

	return []string{host, short}
}

// The verdicts on serve's status.
const (
	VerdictOK        = "ok"
	VerdictMissing   = "missing"
	VerdictElsewhere = "elsewhere"
	VerdictFunnel    = "funnel"
	VerdictUnknown   = "unknown"
)

// ServeVerdict is whether serve forwards https://host to the entry; Target is where it forwards instead.
type ServeVerdict struct {
	Verdict, Target string
}

// serveConfig is the part of tailscale's ipn.ServeConfig the verdict reads.
//
//nolint:tagliatelle // tailscale serve wire format
type serveConfig struct {
	TCP map[string]struct {
		HTTPS bool `json:"HTTPS"`
	} `json:"TCP"`
	Web map[string]struct {
		Handlers map[string]struct {
			Proxy string `json:"Proxy"`
		} `json:"Handlers"`
	} `json:"Web"`
	AllowFunnel map[string]bool         `json:"AllowFunnel"`
	Foreground  map[string]*serveConfig `json:"Foreground"`
}

// ReadServeStatus is the verdict on `tailscale serve status --json` for host forwarded to addr, its background and
// foreground configs alike.
func ReadServeStatus(data []byte, host, addr string) ServeVerdict {
	var top serveConfig
	if err := json.Unmarshal(data, &top); err != nil {
		return ServeVerdict{Verdict: VerdictUnknown}
	}

	key := normal(host) + ":443"
	want := "http://" + addr
	configs := []*serveConfig{&top}

	for _, fg := range top.Foreground {
		if fg != nil {
			configs = append(configs, fg)
		}
	}

	var ok bool

	target := ""

	for _, c := range configs {
		if c.AllowFunnel[key] {
			return ServeVerdict{Verdict: VerdictFunnel}
		}

		proxy := c.Web[key].Handlers["/"].Proxy

		switch {
		case proxy == "":
		case c.TCP["443"].HTTPS && strings.TrimSuffix(proxy, "/") == want:
			ok = true
		default:
			target = proxy
		}
	}

	switch {
	case ok:
		return ServeVerdict{Verdict: VerdictOK}
	case target != "":
		return ServeVerdict{Verdict: VerdictElsewhere, Target: target}
	}

	return ServeVerdict{Verdict: VerdictMissing}
}
