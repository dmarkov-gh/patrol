package cli

import (
	"net"
	"net/netip"
	"path/filepath"
	"strconv"

	"patrol/internal/app"
	"patrol/internal/config"
	"patrol/internal/remote"
)

// remoteGate is what the session gate refuses of the tailnet entry: the ts.net name and its short name, and the port of
// addr; nothing while host is empty.
func remoteGate(host, addr string) (hosts []string, ports []int) {
	hosts = remote.GateNames(host)
	if len(hosts) == 0 {
		return nil, nil
	}

	if _, p, err := net.SplitHostPort(addr); err == nil {
		if n, err := strconv.Atoi(p); err == nil {
			ports = []int{n}
		}
	}

	return hosts, ports
}

// lanDirOf is the LAN certificate's directory under the run one.
func lanDirOf(run string) string { return filepath.Join(run, "remote-lan") }

// lanGate is what the session gate refuses of the LAN entry, on or off: the name and the short name of the certificate in
// dir, none when it does not read, every IPv4 address of own beyond loopback, and port.
func lanGate(dir string, port int, own func() ([]netip.Addr, error)) (hosts []string, ports []int, err error) {
	if name, nerr := remote.LANName(dir); nerr == nil {
		hosts = remote.GateNames(name)
	}

	addrs, err := own()
	if err != nil {
		return nil, nil, err
	}

	for _, a := range addrs {
		if a = a.Unmap(); a.Is4() && !a.IsLoopback() {
			hosts = append(hosts, a.String())
		}
	}

	return hosts, []int{port}, nil
}

// configRemoteGate is what the session gate refuses of both entries for a phone under the config p and the run directory.
func configRemoteGate(p config.Parser, run string) (hosts []string, ports []int, err error) {
	host, addr, lanPort, err := app.RemoteGate(p)
	if err != nil {
		return nil, nil, err
	}

	lanHosts, lanPorts, err := lanGate(lanDirOf(run), lanPort, remote.OwnAddrs)
	if err != nil {
		return nil, nil, err
	}

	hosts, ports = remoteGate(host, addr)

	return append(hosts, lanHosts...), append(ports, lanPorts...), nil
}

// appRemoteGate is configRemoteGate over a's config; an app without a config has no entry for a phone.
func appRemoteGate(a *app.App) (hosts []string, ports []int, err error) {
	if a.Config == nil {
		return nil, nil, nil
	}

	return configRemoteGate(a.Config, a.Paths.Run)
}
