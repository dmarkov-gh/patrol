package remote

import (
	"fmt"
	"net"
	"net/netip"
	"strings"

	"patrol/sdk"
)

// TransportServe is the transport behind `tailscale serve`, which forwards https://HOST to a loopback listener.
const TransportServe = "tailscale-serve"

// Section is the remote section of config.yml: the common blocks, the transport and the second listener serve forwards to.
type Section struct {
	sdk.Common `yaml:",inline"`

	Transport string `yaml:"transport" doc:"how the tailnet reaches the page: tailscale-serve"`
	Addr      string `yaml:"addr"      doc:"the loopback host:port the second listener takes"`
	Host      string `yaml:"host"      doc:"the ts.net name serve answers on; empty keeps the tailnet entry off"`
	CLI       string `yaml:"cli"       doc:"the Tailscale CLI; the macOS app's is Contents/MacOS/Tailscale in its bundle"`

	LANInterface string `yaml:"lan_interface" doc:"the interface of the LAN entry and its phone check, such as en0; empty picks the LAN one"`
	LANPort      int    `yaml:"lan_port"      doc:"the port the LAN entry and its phone check listen on"`

	ConfirmMinutes int `yaml:"confirm_minutes" doc:"how long after a passkey confirmation Read and Seen need none; at most 30, 0: always ask"`
}

// The bounds of lan_port, above the privileged ports, and of confirm_minutes.
const (
	lanPortMin = 1024
	lanPortMax = 65535
	confirmMax = 30
)

// DefaultSection is the section of a site that sets nothing: remote stays off.
func DefaultSection() *Section {
	return &Section{Transport: TransportServe, Addr: "127.0.0.1:7306", CLI: "tailscale", LANPort: 7443, ConfirmMinutes: 10}
}

// Validate refuses a transport patrol has not got, an addr off loopback, a privileged LAN port, an interface that is no
// name and a confirm_minutes out of bounds.
func (s *Section) Validate() error {
	if s.Transport != TransportServe {
		return fmt.Errorf("remote.transport %q: want %s", s.Transport, TransportServe)
	}

	if s.LANPort < lanPortMin || s.LANPort > lanPortMax {
		return fmt.Errorf("remote.lan_port %d: want %d-%d", s.LANPort, lanPortMin, lanPortMax)
	}

	if strings.ContainsAny(s.LANInterface, " \t\n/") {
		return fmt.Errorf("remote.lan_interface %q: want an interface name", s.LANInterface)
	}

	if s.ConfirmMinutes < 0 || s.ConfirmMinutes > confirmMax {
		return fmt.Errorf("remote.confirm_minutes %d: want 0-%d", s.ConfirmMinutes, confirmMax)
	}

	return LoopbackAddr(s.Addr)
}

// LoopbackAddr refuses an addr whose host is neither a loopback IP nor localhost.
func LoopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("remote.addr %q: %w", addr, err)
	}

	if ip, perr := netip.ParseAddr(host); host != "localhost" && (perr != nil || !ip.IsLoopback()) {
		return fmt.Errorf("remote.addr %q: want a loopback host", addr)
	}

	return nil
}
