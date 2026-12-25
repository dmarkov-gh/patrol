package cli

import (
	"context"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/gate"
	"patrol/internal/remote"
	"patrol/internal/security"
)

// freeAddr is a loopback address nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no local port in this sandbox: %v", err)
	}

	defer func() { _ = l.Close() }()

	return l.Addr().String()
}

func TestRemoteEntry(t *testing.T) {
	t.Parallel()

	const host = "patrol.tail0.ts.net"

	page := freeAddr(t)
	raddr := freeAddr(t)
	hosts, ports := remoteGate(host, raddr)

	for _, c := range []struct {
		name   string
		host   string
		listen bool
	}{{"remote off", "", false}, {"nothing listens", host, false}, {"listening", host, true}} {
		gv := gate.Env{Root: t.TempDir(), Web: page}
		if c.host != "" {
			gv.WebHosts, gv.WebPorts = hosts, ports
		}

		e := remoteEntry(raddr, c.host, gv.WebHosts)
		env := &security.Env{Gate: gv, Entries: []security.Entry{e}}

		ids := make([]string, 0, len(e.Checks))
		for _, check := range e.Checks {
			ids = append(ids, check.ID)
		}

		if !slices.Contains(ids, "remote-revoked") || !slices.Contains(ids, "remote-expired") ||
			!slices.Contains(ids, "remote-desktop") || !slices.Contains(ids, "remote-passkey") {
			t.Errorf("%s: checks %v", c.name, ids)
		}

		if c.listen {
			serveTailnet(t, raddr, host)
		}

		for _, check := range slices.Concat(security.PageChecks(), e.Checks) {
			if err := check.Run(t.Context(), env); err != nil {
				t.Errorf("%s: %s: %v", c.name, check.ID, err)
			}
		}
	}
}

func TestLANEntry(t *testing.T) {
	t.Parallel()

	own := func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("fe80::1"),
			netip.MustParseAddr("100.88.3.1")}, nil
	}
	made := filepath.Join(t.TempDir(), "remote-lan")

	if _, err := remote.LANMake(made, "Mac-Studio.local", time.Now()); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name, dir string
		names     int
	}{{"no certificate", filepath.Join(t.TempDir(), "remote-lan"), 2}, {"a certificate", made, 4}} {
		hosts, ports, err := lanGate(c.dir, 7443, own)
		if err != nil || len(hosts) != c.names {
			t.Fatalf("%s: names %v, %v", c.name, hosts, err)
		}

		e := lanEntry("", c.dir, 7443, hosts)
		env := &security.Env{Gate: gate.Env{Root: t.TempDir(), Web: "127.0.0.1:7307", WebHosts: hosts, WebPorts: ports},
			Entries: []security.Entry{e}}

		for _, check := range slices.Concat(security.PageChecks(), e.Checks) {
			if err := check.Run(t.Context(), env); err != nil {
				t.Errorf("%s: %s: %v", c.name, check.ID, err)
			}
		}

		for i, want := range map[int]string{0: "localhost:7443", c.names: "100.88.3.1"} {
			if e.Names[i] != want {
				t.Errorf("%s: names %v, want %s", c.name, e.Names, want)
			}
		}

		env.Gate.WebPorts = nil

		for _, check := range security.PageChecks() {
			if err := check.Run(t.Context(), env); (err == nil) != (check.ID == "page-cookie") {
				t.Errorf("%s: %s with the port let through: %v", c.name, check.ID, err)
			}
		}
	}

	nets := func() ([]remote.LANNet, error) {
		return []remote.LANNet{{Name: "en0", Addr: netip.MustParsePrefix("192.168.1.20/24")}}, nil
	}

	addrOf := func(want string) {
		t.Helper()

		if got, err := lanAddrOf(made, 7443, nets); err != nil || got != want {
			t.Errorf("address %q, %v, want %q", got, err, want)
		}
	}

	addrOf("")

	for iface, want := range map[string]string{"en0": "192.168.1.20:7443", "en7": ""} {
		if err := remote.SaveLANSwitch(made, remote.LANSwitch{Interface: iface, Gateway: "192.168.1.1", MAC: "a4:b:c1:12:3:4", At: 1}); err != nil {
			t.Fatal(err)
		}

		addrOf(want)
	}
}

// serveTailnet serves the tailnet entry of host on addr until the test ends.
func serveTailnet(t *testing.T, addr, host string) {
	t.Helper()

	s, err := twinPage(addr)
	if err != nil {
		t.Fatal(err)
	}

	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		_ = s.ServeTailnet(ctx, ln, remote.TransportServe, remote.ServeRefusal(host))
	}()

	t.Cleanup(func() {
		cancel()
		<-done
	})
}

func TestLoopbackEntry(t *testing.T) {
	t.Parallel()

	addr := freeAddr(t)
	checkUnserved(t, addr, loopbackEntry(addr))
}

func TestViewEntry(t *testing.T) {
	t.Parallel()

	addr := freeAddr(t)
	checkUnserved(t, addr, viewEntry(addr))
}

// checkUnserved holds entry e of the page at addr, which nothing serves, to the page checks: only the probe of its
// listener is skipped.
func checkUnserved(t *testing.T, addr string, e security.Entry) { //nolint:gocritic // a test's value
	t.Helper()

	env := &security.Env{
		Gate:    gate.Env{Root: t.TempDir(), Web: addr, WebPorts: pagePorts(addr)},
		Entries: []security.Entry{e},
	}

	for _, c := range security.PageChecks() {
		err := c.Run(t.Context(), env)

		switch {
		case c.ID == "page":
			if err == nil || !strings.HasPrefix(err.Error(), "skipped") {
				t.Errorf("%s: %v", c.ID, err)
			}
		case err != nil:
			t.Errorf("%s: %v", c.ID, err)
		}
	}
}
