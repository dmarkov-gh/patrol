package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
)

const (
	lanSwitchFile = "entry.json"
	// gatewayShown is how many bytes of scutil's output an unreadable gateway's error holds.
	gatewayShown = 600
)

var (
	errGateway   = errors.New("the gateway is unreadable")
	errLANSwitch = errors.New("the LAN entry's switch is unreadable")
)

// Runner runs a command in env and returns its output.
type Runner func(ctx context.Context, env []string, name string, args ...string) ([]byte, error)

// LANNet is a network interface with its private IPv4 address and that address's subnet.
type LANNet struct {
	Name string
	Addr netip.Prefix
}

// LANNets are the interfaces that are up on a broadcast network with a private IPv4 address.
func LANNets() ([]LANNet, error) {
	all, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("interfaces: %w", err)
	}

	var out []LANNet

	for i := range all {
		f := all[i].Flags
		if f&net.FlagUp == 0 || f&net.FlagBroadcast == 0 || f&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}

		addrs, err := all[i].Addrs()
		if err != nil {
			return nil, fmt.Errorf("interface %s: %w", all[i].Name, err)
		}

		for _, a := range prefixes(addrs) {
			if a.Addr().Is4() && a.Addr().IsPrivate() {
				out = append(out, LANNet{Name: all[i].Name, Addr: a})

				break
			}
		}
	}

	return out, nil
}

func prefixes(addrs []net.Addr) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(addrs))

	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok {
			continue
		}

		ip, ok := netip.AddrFromSlice(ipn.IP)
		ones, _ := ipn.Mask.Size()

		if ok {
			out = append(out, netip.PrefixFrom(ip.Unmap(), ones))
		}
	}

	return out
}

// OwnAddrs are the addresses of every interface of this Mac.
func OwnAddrs() ([]netip.Addr, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, fmt.Errorf("own addresses: %w", err)
	}

	list := prefixes(addrs)
	out := make([]netip.Addr, 0, len(list))

	for _, p := range list {
		out = append(out, p.Addr())
	}

	return out, nil
}

// LANGateway is what one network is told from another by: the IPv4 address of its gateway and that gateway's MAC in
// lower case, as scutil prints it.
type LANGateway struct{ IP, MAC string }

// Scutil runs scutil with stdin as its commands and returns its output.
type Scutil func(ctx context.Context, stdin string) ([]byte, error)

// scDict is one dictionary `show` printed: its top-level values and its text.
type scDict struct {
	values map[string]string
	text   strings.Builder
}

// ReadLANGateway is the gateway of iface's network service, whatever route a VPN holds; it is an error unless every
// service on iface names the same router with the MAC resolved for it.
func ReadLANGateway(ctx context.Context, scutil Scutil, iface string) (LANGateway, error) {
	out, err := scutil(ctx, "list State:/Network/Service/.*/IPv4\n")
	if err != nil {
		return LANGateway{}, fmt.Errorf("%w: %w", errGateway, err)
	}

	var show strings.Builder

	for line := range strings.Lines(string(out)) {
		if _, key, ok := strings.Cut(strings.TrimSpace(line), "] = "); ok {
			show.WriteString("show " + key + "\n")
		}
	}

	if show.Len() > 0 {
		if out, err = scutil(ctx, show.String()); err != nil {
			return LANGateway{}, fmt.Errorf("%w: %w", errGateway, err)
		}
	}

	var (
		gw    LANGateway
		why   string
		shown strings.Builder
	)

	for _, d := range scDicts(string(out)) {
		if d.values["InterfaceName"] != iface {
			continue
		}

		shown.WriteString(d.text.String())

		switch got, bad := serviceGateway(d.values); {
		case bad != "":
			why = bad
		case gw != LANGateway{} && gw != got:
			why = "two services disagree"
		default:
			gw = got
		}
	}

	if why == "" && gw != (LANGateway{}) {
		return gw, nil
	}

	if why == "" {
		why = "no service"
	}

	said := shown.String()
	if said == "" {
		said = string(out)
	}

	said = strings.Join(strings.Fields(said), " ")
	if len(said) > gatewayShown {
		said = strings.ToValidUTF8(said[:gatewayShown], "")
	}

	return LANGateway{}, fmt.Errorf("%w: %s on %s; scutil: %s", errGateway, why, iface, said)
}

// scDicts are the outermost dictionaries of `show`'s output, nested arrays and dictionaries left out of their values.
func scDicts(out string) []*scDict {
	var (
		all   []*scDict
		depth int
	)

	for line := range strings.Lines(out) {
		text := strings.TrimSpace(line)
		opens := strings.HasSuffix(text, "{")

		if opens {
			depth++

			if depth == 1 {
				all = append(all, &scDict{values: map[string]string{}})
			}
		}

		if depth == 0 {
			continue
		}

		d := all[len(all)-1]
		d.text.WriteString(line)

		switch {
		case text == "}":
			depth--
		case depth == 1 && !opens:
			if key, value, ok := strings.Cut(text, " : "); ok {
				d.values[key] = value
			}
		}
	}

	return all
}

// serviceGateway is the gateway one service names, or why it names none.
func serviceGateway(v map[string]string) (gw LANGateway, bad string) {
	ip, err := netip.ParseAddr(v["Router"])
	if err != nil || !ip.Is4() {
		return gw, "no IPv4 router"
	}

	mac := gatewayMAC(v["ARPResolvedHardwareAddress"])

	switch {
	case mac == "":
		return gw, "no MAC of " + ip.String()
	case v["ARPResolvedIPAddress"] != v["Router"]:
		return gw, "the resolved address is not the router " + ip.String()
	}

	return LANGateway{IP: ip.String(), MAC: mac}, ""
}

// gatewayMAC is mac in lower case, "" unless it is six groups of one or two hex digits.
func gatewayMAC(mac string) string {
	mac = strings.ToLower(mac)

	const groups = 6

	parts := strings.Split(mac, ":")
	if len(parts) != groups {
		return ""
	}

	for _, p := range parts {
		if p == "" || len(p) > 2 || strings.Trim(p, "0123456789abcdef") != "" {
			return ""
		}
	}

	return mac
}

// LANSwitch is the LAN entry's switch: the interface and the gateway of the network it was turned on in, and when.
type LANSwitch struct {
	Interface string `json:"interface"`
	Gateway   string `json:"gateway"`
	MAC       string `json:"mac"`
	At        int64  `json:"at"`
}

// ReadLANSwitch reads the switch of dir: false while the entry is off, an unreadable switch included.
func ReadLANSwitch(dir string) (LANSwitch, bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, lanSwitchFile))

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return LANSwitch{}, false, nil
	case err != nil:
		return LANSwitch{}, false, fmt.Errorf("%w: %w", errLANSwitch, err)
	}

	var s LANSwitch
	if err = json.Unmarshal(data, &s); err != nil {
		return LANSwitch{}, false, fmt.Errorf("%w: %w", errLANSwitch, err)
	}

	if s.Interface == "" || s.Gateway == "" || s.MAC == "" {
		return LANSwitch{}, false, fmt.Errorf("%w: it names no network", errLANSwitch)
	}

	return s, true, nil
}

// SaveLANSwitch turns the switch of dir on, beside the certificate LANMake wrote there.
func SaveLANSwitch(dir string, s LANSwitch) error {
	data, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("write the LAN entry's switch: %w", err)
	}

	path := filepath.Join(dir, lanSwitchFile)
	if err = os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return fmt.Errorf("write the LAN entry's switch: %w", err)
	}

	if err = os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("write the LAN entry's switch: %w", err)
	}

	return nil
}

// DropLANSwitch turns the switch of dir off.
func DropLANSwitch(dir string) error {
	if err := os.Remove(filepath.Join(dir, lanSwitchFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the LAN entry's switch: %w", err)
	}

	return nil
}
