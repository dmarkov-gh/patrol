package remote

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"patrol/internal/remote/remotetest"
	"patrol/internal/testkit"
)

const (
	lanName = "mac-studio.local"
	lanKey  = "the-key-of-the-tab"
)

func makeLAN(t *testing.T) (dir string, cert *LANCert) {
	t.Helper()

	dir = filepath.Join(t.TempDir(), "remote-lan")

	cert, err := LANMake(dir, lanName, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	return dir, cert
}

func parseCA(t *testing.T, c *LANCert) *x509.Certificate {
	t.Helper()

	ca, err := x509.ParseCertificate(c.CA)
	if err != nil {
		t.Fatal(err)
	}

	return ca
}

func TestLANCertKeepsNoCAKey(t *testing.T) {
	t.Parallel()

	dir, cert := makeLAN(t)
	ca := parseCA(t, cert)

	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("directory %v: %v", info.Mode(), err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(lanFiles()) {
		t.Fatalf("files %v: %v", entries, err)
	}

	keys := 0

	for _, e := range entries {
		if fi, ierr := e.Info(); ierr != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v, %v", e.Name(), fi.Mode(), ierr)
		}

		raw, rerr := os.ReadFile(filepath.Join(dir, e.Name()))
		if rerr != nil {
			t.Fatal(rerr)
		}

		for block, rest := pem.Decode(raw); block != nil; block, rest = pem.Decode(rest) {
			if block.Type == pemCert {
				continue
			}

			key, kerr := x509.ParsePKCS8PrivateKey(block.Bytes)
			if kerr != nil {
				t.Fatalf("%s: %s: %v", e.Name(), block.Type, kerr)
			}

			keys++

			if ec, ok := key.(*ecdsa.PrivateKey); !ok || ec.PublicKey.Equal(ca.PublicKey) {
				t.Errorf("%s holds the CA key", e.Name())
			}
		}
	}

	if keys != 1 {
		t.Errorf("%d private keys on disk, want the leaf's", keys)
	}
}

func TestLANCertOneName(t *testing.T) {
	t.Parallel()

	const limit = 825 * 24 * time.Hour

	_, cert := makeLAN(t)
	ca, leaf := parseCA(t, cert), cert.TLS.Leaf

	roots := x509.NewCertPool()
	roots.AddCert(ca)

	verify := func(name string) error {
		_, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: name, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})

		return err
	}

	if err := verify(lanName); err != nil {
		t.Errorf("its own name: %v", err)
	}

	for _, other := range []string{"other.local", "sub." + lanName, "example.com", "192.168.1.20"} {
		if verify(other) == nil {
			t.Errorf("the leaf passes for %s", other)
		}
	}

	if len(leaf.DNSNames) != 1 || len(leaf.IPAddresses)+len(leaf.EmailAddresses)+len(leaf.URIs) != 0 || leaf.IsCA {
		t.Errorf("leaf names %v %v, CA %v", leaf.DNSNames, leaf.IPAddresses, leaf.IsCA)
	}

	// Both ends of the validity count.
	if life := leaf.NotAfter.Sub(leaf.NotBefore) + time.Second; life > limit {
		t.Errorf("the leaf lives %v", life)
	}

	if ca.KeyUsage != x509.KeyUsageCertSign || !ca.IsCA || ca.MaxPathLen != 0 || !ca.MaxPathLenZero ||
		len(ca.PermittedDNSDomains) != 1 || ca.PermittedDNSDomains[0] != lanName || !ca.NotAfter.Equal(leaf.NotAfter) {
		t.Errorf("CA usage %v, path %d %v, names %v, ends %v", ca.KeyUsage, ca.MaxPathLen, ca.MaxPathLenZero, ca.PermittedDNSDomains, ca.NotAfter)
	}

	for _, bad := range []string{"", "mac.example.com", "a.b.local", "-mac.local", "mac studio.local", "../x.local"} {
		if _, err := LANMake(filepath.Join(t.TempDir(), "lan"), bad, time.Now()); !errors.Is(err, errLANName) {
			t.Errorf("name %q: %v", bad, err)
		}
	}
}

func TestLANReadHalfWritten(t *testing.T) {
	t.Parallel()

	if _, err := LANRead(filepath.Join(t.TempDir(), "none")); !errors.Is(err, ErrNoLANCert) {
		t.Errorf("no directory: %v", err)
	}

	other, _ := makeLAN(t)

	for _, name := range lanFiles() {
		foreign, err := os.ReadFile(filepath.Join(other, name))
		if err != nil {
			t.Fatal(err)
		}

		for what, spoil := range map[string]func(path string) error{
			"missing": os.Remove,
			"foreign": func(path string) error { return os.WriteFile(path, foreign, 0o600) }, //nolint:gosec // a path of the test's own
		} {
			dir, _ := makeLAN(t)
			if err = spoil(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}

			if _, err = LANRead(dir); !errors.Is(err, errLANFiles) {
				t.Errorf("%s %s: %v", what, name, err)
			}

			if _, err = LANMake(dir, lanName, time.Now()); err != nil {
				t.Errorf("made over a %s %s: %v", what, name, err)
			}
		}
	}

	if err := LANRemove(other); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(other); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("removed: %v", err)
	}
}

func ownOf(list ...string) func() ([]netip.Addr, error) {
	out := make([]netip.Addr, 0, len(list))
	for _, a := range list {
		out = append(out, netip.MustParseAddr(a))
	}

	return func() ([]netip.Addr, error) { return out, nil }
}

// lanClient dials a side on loopback; the side sees each connection come from the address the dial names.
type lanClient struct {
	net.Listener

	from chan net.Addr
	tls  *tls.Config
	// fail are the errors Accept returns, one a call, before it takes a connection.
	fail []error
}

type namedConn struct {
	net.Conn

	from net.Addr
}

func (c *namedConn) RemoteAddr() net.Addr { return c.from }

func (l *lanClient) Accept() (net.Conn, error) {
	if len(l.fail) > 0 {
		err := l.fail[0]
		l.fail = l.fail[1:]

		return nil, err
	}

	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}

	return &namedConn{Conn: conn, from: <-l.from}, nil
}

func (l *lanClient) dial(t *testing.T, from string) net.Conn {
	t.Helper()

	var d net.Dialer

	conn, err := d.DialContext(t.Context(), "tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = conn.Close() })

	if err = conn.SetDeadline(time.Now().Add(testkit.Bound(5 * time.Second))); err != nil {
		t.Fatal(err)
	}

	l.from <- net.TCPAddrFromAddrPort(netip.AddrPortFrom(netip.MustParseAddr(from), 50000))

	return conn
}

// shake is a connection past its TLS handshake, or the error.
func (l *lanClient) shake(t *testing.T, from string) (*tls.Conn, error) {
	t.Helper()

	conn := tls.Client(l.dial(t, from), l.tls)

	err := conn.HandshakeContext(t.Context())

	return conn, err
}

// lanServer is a served side for 192.168.1.0/24 of the Mac 192.168.1.20, whose answers are open streams.
type lanServer struct {
	*lanClient

	side *LANSide
	open atomic.Bool
	stop func()
	done chan error

	mu    sync.Mutex
	heard map[string]int
}

func (s *lanServer) count(reason string) int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.heard[reason]
}

func serveLANSide(t *testing.T, fail ...error) *lanServer {
	t.Helper()

	_, cert := makeLAN(t)

	var lc net.ListenConfig

	ln, err := lc.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(parseCA(t, cert))

	l := &lanClient{Listener: ln, fail: fail, from: make(chan net.Addr), tls: &tls.Config{RootCAs: roots, ServerName: lanName, MinVersion: tls.VersionTLS12}}
	s := &lanServer{lanClient: l, done: make(chan error, 1), heard: map[string]int{}}
	s.open.Store(true)
	s.side = &LANSide{Cert: cert, Port: 7443, Net: netip.MustParsePrefix("192.168.1.0/24"), Own: ownOf("192.168.1.20"), Open: s.open.Load}

	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("first"))
		_ = http.NewResponseController(w).Flush()

		<-r.Context().Done()
	})}

	ctx, cancel := context.WithCancel(t.Context())
	s.stop = cancel

	t.Cleanup(cancel)

	go func() {
		s.done <- s.side.Serve(ctx, l, srv, func(_ netip.Addr, reason string, _ error) {
			s.mu.Lock()
			defer s.mu.Unlock()

			s.heard[reason]++
		})
	}()

	return s
}

const lanPhoneAddr = "192.168.1.23"

func TestLANSideAcceptErrors(t *testing.T) {
	t.Parallel()

	// http.Server type-asserts net.Error, so the temporary errno stays unwrapped.
	if _, err := serveLANSide(t, syscall.EMFILE).shake(t, lanPhoneAddr); err != nil {
		t.Errorf("after EMFILE: %v", err)
	}

	broken := errors.New("broken listener")

	s := serveLANSide(t, broken)
	testkit.Eventually(t, "serve ends on a permanent error", func() bool { return len(s.done) > 0 })

	if t.Failed() {
		return
	}

	if err := <-s.done; !errors.Is(err, broken) {
		t.Errorf("serve ended with %v", err)
	}
}

func TestLANSideServesTLSOnly(t *testing.T) {
	t.Parallel()

	l := serveLANSide(t)

	plain := l.dial(t, lanPhoneAddr)
	if _, err := plain.Write([]byte("GET / HTTP/1.1\r\nHost: " + l.side.Host() + "\r\n\r\n")); err != nil {
		t.Fatal(err)
	}

	if got, _ := io.ReadAll(plain); bytes.Contains(got, []byte("HTTP/")) {
		t.Errorf("plain http is answered %q", got)
	}

	old := l.tls.Clone()
	old.MaxVersion = tls.VersionTLS12

	if err := tls.Client(l.dial(t, lanPhoneAddr), old).HandshakeContext(t.Context()); err == nil {
		t.Error("TLS 1.2 passes")
	}

	for _, from := range []string{"192.168.1.20", "192.168.2.23"} {
		if _, err := l.shake(t, from); err == nil {
			t.Errorf("%s gets a handshake", from)
		}
	}

	l.open.Store(false)

	if _, err := l.shake(t, lanPhoneAddr); err == nil {
		t.Error("a closed side shakes hands")
	}

	for reason, want := range map[string]int{RefusedTLS: 2, RefusedOwn: 1, RefusedAddress: 1} {
		testkit.Eventually(t, "the side hears "+reason, func() bool { return l.count(reason) == want })
	}
}

func TestLANSideServes(t *testing.T) {
	t.Parallel()

	l := serveLANSide(t)

	stream, err := l.shake(t, lanPhoneAddr)
	if err != nil {
		t.Fatal(err)
	}

	for i := range lanAddrConns - 1 {
		if _, err = l.shake(t, lanPhoneAddr); err != nil {
			t.Fatalf("connection %d: %v", i+2, err)
		}
	}

	if _, err = l.shake(t, lanPhoneAddr); err == nil {
		t.Errorf("one address holds %d connections", lanAddrConns+1)
	}

	if _, err = l.shake(t, "192.168.1.24"); err != nil {
		t.Errorf("another address beside a full one: %v", err)
	}

	if _, err = stream.Write([]byte("GET / HTTP/1.1\r\nHost: " + l.side.Host() + "\r\n\r\n")); err != nil {
		t.Fatal(err)
	}

	in := bufio.NewReader(stream)
	if line, rerr := in.ReadString('\n'); rerr != nil || !strings.Contains(line, "200") {
		t.Fatalf("stream %q: %v", line, rerr)
	}

	l.stop()

	if err = <-l.done; err != nil {
		t.Errorf("serve: %v", err)
	}

	var late net.Error
	if _, err = io.Copy(io.Discard, in); errors.As(err, &late) && late.Timeout() {
		t.Error("the stream outlives the side")
	}
}

func TestLANSideRefuses(t *testing.T) {
	t.Parallel()

	_, cert := makeLAN(t)
	side := &LANSide{Cert: cert, Port: 7443, Net: netip.MustParsePrefix("192.168.1.0/24"), Own: ownOf("192.168.1.20", "::ffff:192.168.1.21")}
	failing := *side
	failing.Own = func() ([]netip.Addr, error) { return nil, errors.New("no interfaces") }

	const host = lanName + ":7443"

	for _, c := range []struct {
		name, method, host, origin, from string
		plain                            bool
		side                             *LANSide
		want                             string
	}{
		{name: "a read"},
		{name: "a write", method: http.MethodPost, origin: "https://" + host},
		{name: "plain http", plain: true, want: RefusedProto},
		{name: "no port", host: lanName, want: RefusedHost},
		{name: "another case", host: "Mac-Studio.local:7443", want: RefusedHost},
		{name: "by address", host: "192.168.1.20:7443", want: RefusedHost},
		{name: "another name", host: "evil.example:7443", want: RefusedHost},
		{name: "no origin", method: http.MethodPost, want: RefusedOrigin},
		{name: "another origin", method: http.MethodPost, origin: "https://" + lanName, want: RefusedOrigin},
		{name: "an http origin", method: http.MethodDelete, origin: "http://" + host, want: RefusedOrigin},
		{name: "own address", from: "192.168.1.20:5", want: RefusedOwn},
		{name: "own address mapped", from: "[::ffff:192.168.1.20]:5", want: RefusedOwn},
		{name: "own address listed mapped", from: "192.168.1.21:5", want: RefusedOwn},
		{name: "another subnet", from: "192.168.2.23:5", want: RefusedAddress},
		{name: "no address", from: "@", want: RefusedAddress},
		{name: "own addresses fail", side: &failing, want: RefusedAddress},
	} {
		for _, forged := range []bool{false, true} {
			r := httptest.NewRequestWithContext(t.Context(), cmp.Or(c.method, http.MethodGet), "/patrol", http.NoBody)
			r.Host, r.RemoteAddr = cmp.Or(c.host, host), cmp.Or(c.from, "192.168.1.23:5")
			r.TLS = &tls.ConnectionState{}

			if c.plain {
				r.TLS = nil
			}

			if c.origin != "" {
				r.Header.Set("Origin", c.origin)
			}

			if forged {
				for k, v := range map[string]string{"X-Forwarded-For": "192.168.1.23", "X-Forwarded-Proto": "https", "X-Forwarded-Host": host,
					"Tailscale-User-Login": login, "Tailscale-Funnel-Request": "?1"} {
					r.Header.Set(k, v)
				}
			}

			if got := cmp.Or(c.side, side).Refuse(r); got != c.want {
				t.Errorf("%s, forged %v: %q, want %q", c.name, forged, got, c.want)
			}

			via := LANTransport(host)
			if gotLogin, node := via.Caller(r); gotLogin != "" || c.from == "" && node != "192.168.1.23" {
				t.Errorf("%s, forged %v: caller %q %q", c.name, forged, gotLogin, node)
			}
		}
	}
}

func TestRefusalCap(t *testing.T) {
	t.Parallel()

	clk := &clock{at: time.Unix(1_800_000_000, 0)}
	c := NewRefusalCap(clk.now)

	// many calls take n times: how often it said record, and on which record it said last.
	many := func(n int, take func(i int) (bool, bool)) (records, last int) {
		for i := range n {
			record, end := take(i)
			if record {
				records++
			}

			if end {
				last = records
			}
		}

		return records, last
	}

	scan := func(i int) (bool, bool) { return c.Stranger(netip.MustParseAddr("10.0.0." + strconv.Itoa(i))) }
	one := func(int) (bool, bool) { return c.Stranger(netip.MustParseAddr("10.0.1.1")) }

	for round := range 2 {
		for _, s := range []struct {
			name string
			take func(int) (bool, bool)
			want int
		}{
			{"one address", one, capAddr}, {"a scan", scan, capStrangers - capAddr},
			{"a phone", func(int) (bool, bool) { return c.Device(1) }, capDevice}, {"this Mac", func(int) (bool, bool) { return c.Own() }, capOwn},
		} {
			if records, last := many(200, s.take); records != s.want || last != s.want {
				t.Errorf("round %d, %s: %d recorded, the last %d, want %d", round, s.name, records, last, s.want)
			}
		}

		if len(c.addrs) > capStrangers {
			t.Errorf("%d addresses kept", len(c.addrs))
		}

		clk.add(capWindow)
	}
}

func TestReadLANGateway(t *testing.T) {
	t.Parallel()

	// The shape `show` prints, with made-up addresses.
	service := func(iface, router, resolved, mac string) string {
		arp := ""
		if mac != "" {
			arp = "  ARPResolvedHardwareAddress : " + mac + "\n  ARPResolvedIPAddress : " + resolved + "\n"
		}

		return "<dictionary> {\n" + arp + `  AdditionalRoutes : <array> {
    0 : <dictionary> {
      DestinationAddress : 169.254.0.0
      SubnetMask : 255.255.0.0
    }
  }
  Addresses : <array> {
    0 : 192.168.1.20
  }
  InterfaceName : ` + iface + "\n  Router : " + router + "\n}\n"
	}
	vpn := service("utun9", "100.64.0.1", "", "")
	home := service("en0", "192.168.1.1", "192.168.1.1", "A4:0b:c1:12:03:04")

	const list = "  subKey [0] = State:/Network/Service/A/IPv4\n  subKey [1] = State:/Network/Service/B/IPv4\n"

	failed := errors.New("exit status 1")

	for _, c := range []struct {
		name, list, show string
		err              error
		want, says       string
	}{
		{name: "among VPN ones", list: list, show: vpn + home, want: "a4:0b:c1:12:03:04"},
		{name: "two that agree", list: list, show: home + home, want: "a4:0b:c1:12:03:04"},
		{name: "no MAC", list: list, show: service("en0", "192.168.1.1", "", ""), says: "Router : 192.168.1.1"},
		{name: "not a MAC", list: list, show: service("en0", "192.168.1.1", "192.168.1.1", "zz:1:2:3:4:5"), says: "zz:1:2:3:4:5"},
		{name: "resolved another address", list: list, show: service("en0", "192.168.1.1", "192.168.1.2", "a4:0b:c1:12:03:04"),
			says: "192.168.1.2"},
		{name: "no service", list: list, show: vpn, says: "utun9"},
		{name: "no keys", list: "  no keys\n", says: "no keys"},
		{name: "two that disagree", list: list, show: home + service("en0", "192.168.1.1", "192.168.1.1", "a4:0b:c1:12:03:05"),
			says: "12:03:05"},
		{name: "scutil fails", err: failed, says: failed.Error()},
		{name: "denied", list: "Permission denied\n", says: "Permission denied"},
	} {
		scutil := func(_ context.Context, stdin string) ([]byte, error) {
			switch stdin {
			case "list State:/Network/Service/.*/IPv4\n":
				return []byte(c.list), c.err
			case "show State:/Network/Service/A/IPv4\nshow State:/Network/Service/B/IPv4\n":
				return []byte(c.show), nil
			}

			t.Errorf("%s: scutil %q", c.name, stdin)

			return nil, failed
		}

		gw, err := ReadLANGateway(t.Context(), scutil, "en0")
		if gw.MAC != c.want || (err == nil) != (c.want != "") ||
			err != nil && (!errors.Is(err, errGateway) || !strings.Contains(err.Error(), c.says)) {
			t.Errorf("%s: %+v, %v", c.name, gw, err)
		}
	}
}

func TestLANSwitch(t *testing.T) {
	t.Parallel()

	dir, _ := makeLAN(t)
	want := LANSwitch{Interface: "en0", Gateway: "192.168.1.1", MAC: "a4:b:c1:12:3:4", At: 7}

	read := func(on bool, fails bool) {
		t.Helper()

		got, is, err := ReadLANSwitch(dir)
		if is != on || (err != nil) != fails || on && got != want {
			t.Errorf("switch %+v %v, %v", got, is, err)
		}
	}

	read(false, false)

	if err := SaveLANSwitch(dir, want); err != nil {
		t.Fatal(err)
	}

	read(true, false)

	if info, err := os.Stat(filepath.Join(dir, lanSwitchFile)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}

	if cert, err := LANRead(dir); err != nil || cert.Name != lanName {
		t.Errorf("the certificate beside the switch: %v", err)
	}

	for _, bad := range []string{"{", "{}"} {
		if err := os.WriteFile(filepath.Join(dir, lanSwitchFile), []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}

		read(false, true)
	}

	for range 2 {
		if err := DropLANSwitch(dir); err != nil {
			t.Fatal(err)
		}

		read(false, false)
	}
}

// lanPhone is a check on loopback with a client that stands for the phone.
type lanPhone struct {
	check *LANCheck
	addr  string
	tls   *tls.Config

	mu    sync.Mutex
	steps []LANStep
}

// newLANPhone runs a check whose subnet is loopback and whose own address is another one, both changed by edit.
func newLANPhone(t *testing.T, edit func(*LANCheck)) *lanPhone {
	t.Helper()

	_, cert := makeLAN(t)

	var lc net.ListenConfig

	ln, err := lc.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatal(ln.Addr())
	}

	roots := x509.NewCertPool()
	roots.AddCert(parseCA(t, cert))

	p := &lanPhone{addr: ln.Addr().String(), tls: &tls.Config{RootCAs: roots, ServerName: lanName, MinVersion: tls.VersionTLS12}}
	p.check = &LANCheck{Cert: cert, Port: addr.Port, Net: netip.MustParsePrefix("127.0.0.0/8"), Own: ownOf("192.168.1.20"),
		Key: sha256.Sum256([]byte(lanKey)), Now: time.Now, Report: func(s LANStep) {
			p.mu.Lock()
			defer p.mu.Unlock()

			p.steps = append(p.steps, s)
		}}

	if edit != nil {
		edit(p.check)
	}

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)

	go func() { done <- p.check.Serve(ctx, ln) }()

	t.Cleanup(func() {
		cancel()

		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	})

	return p
}

// last is the newest report of step.
func (p *lanPhone) last(step string) LANStep {
	p.mu.Lock()
	defer p.mu.Unlock()

	for _, s := range slices.Backward(p.steps) {
		if s.Step == step {
			return s
		}
	}

	return LANStep{}
}

// request sends one request to the check, changed by spoil, and answers its status and body.
func (p *lanPhone) request(t *testing.T, method, path string, body any, spoil func(*http.Request)) (status int, answer map[string]string, err error) {
	t.Helper()

	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequestWithContext(t.Context(), method, "https://"+p.check.Host()+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Origin", "https://"+p.check.Host())

	if spoil != nil {
		spoil(req)
	}

	tr := &http.Transport{TLSClientConfig: p.tls, DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer

		return d.DialContext(ctx, "tcp4", p.addr)
	}}

	resp, err := (&http.Client{Transport: tr, Timeout: testkit.Bound(5 * time.Second)}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()

	if method == http.MethodPost {
		_ = json.NewDecoder(resp.Body).Decode(&answer)
	}

	return resp.StatusCode, answer, nil
}

// post is a post that must reach the check.
func (p *lanPhone) post(t *testing.T, path string, body map[string]any) (status int, answer map[string]string) {
	t.Helper()

	if _, ok := body["key"]; !ok {
		body["key"] = lanKey
	}

	status, answer, err := p.request(t, http.MethodPost, path, body, nil)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}

	return status, answer
}

func (p *lanPhone) offer(t *testing.T, kind string) string {
	t.Helper()

	status, a := p.post(t, "/challenge", map[string]any{"kind": kind})
	if status != http.StatusOK || a["challenge"] == "" || a["rp"] != lanName {
		t.Fatalf("challenge %s: %d %v", kind, status, a)
	}

	return a["challenge"]
}

// own sets the relying party the browser takes from the page: the name without its port.
func own(p *remotetest.Parts) { p.RP = lanName }

func (p *lanPhone) register(t *testing.T, key *remotetest.Key, challenge string, spoil ...func(*remotetest.Parts)) int {
	t.Helper()

	a := key.Register(t, p.check.Host(), challenge, append([]func(*remotetest.Parts){own}, spoil...)...)
	status, _ := p.post(t, "/register", map[string]any{"credential": a.Credential, "client": a.ClientData, "auth": a.AuthData,
		"public_key": key.SPKI, "algorithm": algES256})

	return status
}

func (p *lanPhone) assert(t *testing.T, key *remotetest.Key, challenge string, spoil ...func(*remotetest.Parts)) int {
	t.Helper()

	a := key.Assert(t, p.check.Host(), challenge, append([]func(*remotetest.Parts){own}, spoil...)...)
	status, _ := p.post(t, "/assert", map[string]any{"credential": a.Credential, "client": a.ClientData, "auth": a.AuthData,
		"signature": a.Signature})

	return status
}

func TestLANCheckSteps(t *testing.T) {
	t.Parallel()

	p := newLANPhone(t, nil)
	key := remotetest.NewKey(t)

	trust := p.tls
	p.tls = &tls.Config{RootCAs: x509.NewCertPool(), ServerName: lanName, MinVersion: tls.VersionTLS13}

	if _, _, err := p.request(t, http.MethodGet, "/", nil, nil); err == nil {
		t.Fatal("a phone that does not trust the CA got the page")
	}

	testkit.Eventually(t, "the refused certificate is reported", func() bool {
		s := p.last(LANStepTLS)

		return s.Outcome == LANFailed && s.Error != ""
	})

	p.tls = trust

	if status, _, err := p.request(t, http.MethodGet, "/", nil, nil); err != nil || status != http.StatusOK {
		t.Fatalf("page: %d, %v", status, err)
	}

	if s := p.last(LANStepPage); s.Outcome != "" {
		t.Errorf("the page counts as opened without its key: %+v", s)
	}

	_, _ = p.post(t, "/fail", map[string]any{"step": LANStepRegister, "error": "NotAllowedError: no\n" + strings.Repeat("я", maxValue)})

	if s := p.last(LANStepRegister); s.Outcome != LANFailed || !strings.HasPrefix(s.Error, "NotAllowedError: no ") || len(s.Error) > maxValue {
		t.Errorf("reported failure %+v", s)
	}

	if got := p.register(t, key, p.offer(t, lanCreate)); got != http.StatusOK {
		t.Errorf("register: %d", got)
	}

	if got := p.assert(t, key, p.offer(t, lanGet)); got != http.StatusOK {
		t.Errorf("assert: %d", got)
	}

	for _, step := range []string{LANStepTLS, LANStepPage, LANStepRegister, LANStepAssert} {
		if s := p.last(step); s.Outcome != LANOK || s.Error != "" || s.At.IsZero() {
			t.Errorf("%s: %+v", step, s)
		}
	}
}

func TestLANCheckRefuses(t *testing.T) {
	t.Parallel()

	addrs := func(list ...string) func(*LANCheck) { return func(c *LANCheck) { c.Own = ownOf(list...) } }

	for name, edit := range map[string]func(*LANCheck){
		"own address":         addrs("192.168.1.20", "127.0.0.1"),
		"own address mapped":  addrs("::ffff:127.0.0.1"),
		"another subnet":      func(c *LANCheck) { c.Net = netip.MustParsePrefix("192.168.1.0/24") },
		"own addresses fail":  func(c *LANCheck) { c.Own = func() ([]netip.Addr, error) { return nil, errors.New("no interfaces") } },
		"no TLS 1.3 on phone": nil,
	} {
		p := newLANPhone(t, edit)
		if edit == nil {
			p.tls.MaxVersion = tls.VersionTLS12
		}

		if _, _, err := p.request(t, http.MethodPost, "/challenge", map[string]string{"key": lanKey, "kind": lanCreate}, nil); err == nil {
			t.Errorf("%s: answered", name)
		}

		if s := p.last(LANStepPage); s.Outcome != "" {
			t.Errorf("%s: %+v", name, s)
		}
	}

	p := newLANPhone(t, nil)
	port := strconv.Itoa(p.check.Port)

	for name, spoil := range map[string]func(*http.Request){
		"another host":   func(r *http.Request) { r.Host = "other.local:" + port },
		"no port":        func(r *http.Request) { r.Host = lanName },
		"address":        func(r *http.Request) { r.Host = p.addr },
		"another origin": func(r *http.Request) { r.Header.Set("Origin", "https://"+lanName) },
		"no origin":      func(r *http.Request) { r.Header.Del("Origin") },
	} {
		status, _, err := p.request(t, http.MethodPost, "/challenge", map[string]string{"key": lanKey, "kind": lanCreate}, spoil)
		if err != nil || status != http.StatusForbidden {
			t.Errorf("%s: %d, %v", name, status, err)
		}
	}

	for _, path := range []string{"/challenge", "/register", "/assert", "/fail"} {
		for _, k := range []string{"", "another-key"} {
			if status, _ := p.post(t, path, map[string]any{"key": k, "kind": lanCreate, "step": LANStepRegister}); status != http.StatusForbidden {
				t.Errorf("%s with the key %q: %d", path, k, status)
			}
		}
	}

	if status, _ := p.post(t, "/challenge", map[string]any{"pad": strings.Repeat("x", lanBodyMax)}); status != http.StatusBadRequest {
		t.Errorf("a body over the limit: %d", status)
	}

	for _, step := range []string{LANStepPage, LANStepRegister, LANStepAssert} {
		if s := p.last(step); s.Outcome != "" {
			t.Errorf("a refused request recorded %+v", s)
		}
	}

	key := remotetest.NewKey(t)
	failed := func(name, step string, status int) {
		t.Helper()

		if s := p.last(step); status != http.StatusBadRequest || s.Outcome != LANFailed {
			t.Errorf("%s: %d, %+v", name, status, s)
		}
	}

	failed("no passkey yet", LANStepAssert, p.assert(t, key, p.offer(t, lanGet)))
	failed("unverified", LANStepRegister, p.register(t, key, p.offer(t, lanCreate), func(a *remotetest.Parts) { a.Flags &^= remotetest.Verified }))
	failed("origin without the port", LANStepRegister,
		p.register(t, key, p.offer(t, lanCreate), func(a *remotetest.Parts) { a.Origin = "https://" + lanName }))

	used := p.offer(t, lanCreate)
	if got := p.register(t, key, used); got != http.StatusOK {
		t.Fatalf("register: %d", got)
	}

	failed("a used challenge", LANStepRegister, p.register(t, key, used))
	failed("the challenge of a registration", LANStepAssert, p.assert(t, key, p.offer(t, lanCreate)))
	failed("another key", LANStepAssert, p.assert(t, key, p.offer(t, lanGet), func(a *remotetest.Parts) { a.Forged = true }))
}
