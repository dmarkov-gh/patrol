package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/testkit"
	sdkremote "patrol/sdk/remote"
)

const testLANKey = "the-key-of-the-tab"

func keyDigest() string {
	d := sha256.Sum256([]byte(testLANKey))

	return hex.EncodeToString(d[:])
}

const homeGateway = "a4:0b:c1:12:03:04"

// mac is the Mac the LAN part reads: its Bonjour name, its clock, its address on en0 and the MAC address of its gateway, ""
// when scutil has none.
type mac struct {
	mu      sync.Mutex
	name    string
	ahead   time.Duration
	addr    netip.Prefix
	gateway string
}

func (m *mac) join(addr, gateway string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.addr, m.gateway = netip.MustParsePrefix(addr), gateway
}

func (m *mac) nets() ([]sdkremote.LANNet, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	return []sdkremote.LANNet{{Name: "en0", Addr: m.addr}}, nil
}

func (m *mac) set(name string, ahead time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.name, m.ahead = name, ahead
}

func (m *mac) run(_ context.Context, _ []string, name string, args ...string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if name+" "+strings.Join(args, " ") == "/usr/sbin/scutil --get LocalHostName" {
		return []byte(m.name + "\n"), nil
	}

	return nil, errors.New("exit status 1")
}

func (m *mac) scutil(_ context.Context, stdin string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if strings.HasPrefix(stdin, "list ") {
		return []byte("  subKey [0] = State:/Network/Service/EN0/IPv4\n"), nil
	}

	resolved := ""
	if m.gateway != "" {
		resolved = "  ARPResolvedHardwareAddress : " + m.gateway + "\n  ARPResolvedIPAddress : 127.0.0.1\n"
	}

	return []byte("<dictionary> {\n" + resolved + "  InterfaceName : en0\n  Router : 127.0.0.1\n}\n"), nil
}

func (m *mac) now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()

	return time.Now().Add(m.ahead)
}

// fakeMac gives r's LAN part a Mac whose LAN is loopback, so the test is another machine of it.
func fakeMac(r *Remote) *mac {
	m := &mac{name: "Mac-Studio", addr: netip.MustParsePrefix("127.0.0.1/8"), gateway: homeGateway}
	r.lan.run, r.lan.scutil, r.lan.now, r.lan.interfaces = m.run, m.scutil, m.now, m.nets
	r.lan.entry.every = 10 * time.Millisecond
	r.lan.source = func(context.Context) netip.Addr { return netip.Addr{} }
	r.lan.own = func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("192.168.1.20")}, nil }

	return m
}

// send runs a page command of r as the page does.
func send(t *testing.T, r *Remote, name, arg string) error {
	t.Helper()

	m := r.Module()

	for i := range m.Commands {
		if m.Commands[i].Name == name {
			_, err := m.Commands[i].Run(t.Context(), arg)

			return err
		}
	}

	t.Fatalf("no command %s", name)

	return nil
}

func must(t *testing.T, r *Remote, name, arg string) {
	t.Helper()

	if err := send(t, r, name, arg); err != nil {
		t.Fatalf("%s %s: %v", name, arg, err)
	}
}

// phone posts to r's open check as a phone that trusts the CA, answering the status, 0 when nothing listens.
func phone(t *testing.T, r *Remote, port, path string, body map[string]string) int {
	t.Helper()

	der, err := base64.StdEncoding.DecodeString(r.lan.board().CA)
	if err != nil {
		t.Fatal(err)
	}

	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca)

	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}

	origin := "https://mac-studio.local:" + port

	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, origin+path, bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Origin", origin)

	tr := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13},
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer

			return d.DialContext(ctx, "tcp4", "127.0.0.1:"+port)
		}}

	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		return 0
	}

	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()

	return resp.StatusCode
}

// openCheck opens a check and answers its port.
func openCheck(t *testing.T, r *Remote) string {
	t.Helper()

	must(t, r, CmdLANCheck, keyDigest())

	c := r.lan.board().Check
	if c == nil || c.SHA256 != keyDigest() || !strings.HasPrefix(c.Origin, "https://mac-studio.local:") {
		t.Fatalf("open check %+v", c)
	}

	return strings.TrimPrefix(c.Origin, "https://mac-studio.local:")
}

func fail(t *testing.T, r *Remote, port, why string) {
	t.Helper()

	if got := phone(t, r, port, "/fail", map[string]string{"key": testLANKey, "step": "register", "error": why}); got != http.StatusOK {
		t.Fatalf("fail: %d", got)
	}
}

// wantNoKey fails when the block or a check event holds the leaf's key or the check's.
func wantNoKey(t *testing.T, r *Remote, h *host) {
	t.Helper()

	full, err := r.board(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	shown, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}

	key, err := os.ReadFile(filepath.Join(r.lan.dir, "leaf.key"))
	if err != nil {
		t.Fatal(err)
	}

	secret := strings.Split(string(key), "\n")[1]
	if strings.Contains(string(shown), secret) || strings.Contains(string(shown), testLANKey) {
		t.Errorf("the block holds a key: %s", shown)
	}

	events := kinds(t, h.db, sdkremote.KindLANCheck)
	if len(events) != 2 {
		t.Errorf("events %+v", events)
	}

	for i := range events {
		if strings.Contains(string(events[i].Payload)+events[i].Text, testLANKey) {
			t.Errorf("an event holds the check's key: %+v", events[i])
		}
	}
}

func TestLANWithoutHost(t *testing.T) {
	t.Parallel()

	r, h, _ := newRemote(t, "")
	start(t, r)

	testkit.Eventually(t, "the Bonjour name is read", func() bool { return r.lan.board().NameNow == "mac-studio.local" })

	if err := send(t, r, CmdLANCheck, keyDigest()); !errors.Is(err, sdkremote.ErrNoLANCert) {
		t.Errorf("a check without a certificate: %v", err)
	}

	must(t, r, CmdLANMake, "")

	v := r.lan.board()
	if !v.Made || v.Name != "mac-studio.local" || v.NameNow != "" || v.Expiring || v.Error != "" || v.CA == "" ||
		time.Until(time.Unix(v.Ends, 0)) < 800*24*time.Hour || !strings.HasSuffix(v.Reveal, "/remote-lan/ca.cer") {
		t.Errorf("made %+v", v)
	}

	port := openCheck(t, r)
	fail(t, r, port, "NotAllowedError")
	wantNoKey(t, r, h)

	body := map[string]string{"key": testLANKey, "kind": "create"}

	next := openCheck(t, r)
	if phone(t, r, next, "/challenge", body) != http.StatusOK || phone(t, r, port, "/challenge", body) != 0 {
		t.Error("the second check does not replace the first")
	}

	must(t, r, CmdLANCheck, "-")

	if v = r.lan.board(); v.Check != nil || phone(t, r, next, "/challenge", body) != 0 {
		t.Errorf("stopped %+v", v)
	}

	port = openCheck(t, r)
	must(t, r, CmdLANRemove, "")

	if _, err := os.Stat(r.lan.dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("removed: %v", err)
	}

	if v = r.lan.board(); v.Made || v.CA != "" || v.Check != nil || len(v.Steps) != 0 || status(t, "127.0.0.1:"+port) != 0 {
		t.Errorf("removed %+v", v)
	}
}

func TestLANCheckEnds(t *testing.T) {
	t.Parallel()

	short, _, _ := newRemote(t, "")
	short.lan.life = time.Millisecond

	start(t, short)
	must(t, short, CmdLANMake, "")
	must(t, short, CmdLANCheck, keyDigest())

	testkit.Eventually(t, "the check ends by itself", func() bool { return short.lan.board().Check == nil })

	r, h, _ := newRemote(t, "")
	start(t, r)
	must(t, r, CmdLANMake, "")

	port := openCheck(t, r)

	switchTo(t, r, h, false)

	m := r.Module()
	for i := range m.Subscriptions {
		if m.Subscriptions[i].Kind == kindOff {
			if err := m.Subscriptions[i].Run(t.Context(), h.db, nil); err != nil {
				t.Fatal(err)
			}
		}
	}

	testkit.Eventually(t, "the check ends with the feature", func() bool { return r.lan.board().Check == nil })

	if got := phone(t, r, port, "/fail", nil); got != 0 {
		t.Errorf("the closed check answers %d", got)
	}

	if err := send(t, r, CmdLANCheck, keyDigest()); !errors.Is(err, errLANOff) {
		t.Errorf("a check with the feature off: %v", err)
	}
}

// entryPortOf is the port of r's entry once it is running.
func entryPortOf(t *testing.T, r *Remote) string {
	t.Helper()

	testkit.Eventually(t, "the entry is running", func() bool { return r.lan.board().Entry.State == StateRunning })

	e := r.lan.board().Entry
	port := strings.TrimPrefix(e.Address, "https://mac-studio.local:")

	if !e.On || e.Listen != "127.0.0.1:"+port || e.Interface != "en0" || e.Why != "" {
		t.Errorf("a running entry: %+v", e)
	}

	if phone(t, r, port, "/patrol", nil) == 0 {
		t.Error("a running entry answers nobody")
	}

	return port
}

// wantEntry waits for the entry's state, in which port, unless empty, answers nobody.
func wantEntry(t *testing.T, r *Remote, port, state string) LANEntryView {
	t.Helper()

	testkit.Eventually(t, "the entry is "+state, func() bool { return r.lan.board().Entry.State == state })

	if port != "" && phone(t, r, port, "/patrol", nil) != 0 {
		t.Errorf("%s: the port answers", state)
	}

	return r.lan.board().Entry
}

// wantDown fails unless the journal holds one remote.lan-down per reason, oldest first.
func wantDown(t *testing.T, h *host, reasons ...string) {
	t.Helper()

	events := kinds(t, h.db, sdkremote.KindLANDown)
	got := make([]string, 0, len(events))

	for i := range events {
		var p map[string]string
		if err := json.Unmarshal(events[i].Payload, &p); err != nil {
			t.Fatal(err)
		}

		got = append(got, p[keyReason])
	}

	if !slices.Equal(got, reasons) {
		t.Errorf("closed for %q, want %q", got, reasons)
	}
}

func pairLAN(t *testing.T, r *Remote) {
	t.Helper()

	ctx := t.Context()

	key, _, err := r.devices.Pair(ctx, sdkremote.TransportLAN)
	if err != nil {
		t.Fatal(err)
	}

	c, err := r.devices.Claim(ctx, sdkremote.TransportLAN, key, "", "192.168.1.23", "Phone")
	if err != nil {
		t.Fatal(err)
	}

	if err = r.devices.Approve(ctx, c.ID, c.Code); err != nil {
		t.Fatal(err)
	}

	if _, _, err = r.devices.Poll(ctx, sdkremote.TransportLAN, c.Pending); err != nil {
		t.Fatal(err)
	}
}

func TestLANEntrySwitch(t *testing.T) {
	t.Parallel()

	r, h, _ := newRemote(t, "")
	m := fakeMac(r)
	start(t, r)

	if err := send(t, r, CmdLANOn, ""); !errors.Is(err, sdkremote.ErrNoLANCert) {
		t.Errorf("on without a certificate: %v", err)
	}

	must(t, r, CmdLANMake, "")
	m.join("127.0.0.1/8", "")

	if err := send(t, r, CmdLANOn, ""); err == nil {
		t.Error("on without a readable gateway")
	}

	if _, on, err := sdkremote.ReadLANSwitch(r.lan.dir); on || err != nil || wantEntry(t, r, "", StateOff).On ||
		len(kinds(t, h.db, sdkremote.KindLANUp)) != 0 {
		t.Errorf("the entry is on by itself: %v, %v", on, err)
	}

	m.join("127.0.0.1/8", homeGateway)

	check := openCheck(t, r)
	must(t, r, CmdLANOn, "")
	must(t, r, CmdLANOn, "")

	port := entryPortOf(t, r)
	if r.lan.board().Check != nil || check != port && phone(t, r, check, "/fail", nil) != 0 {
		t.Error("the check stays open beside the entry")
	}

	if err := send(t, r, CmdLANCheck, keyDigest()); !errors.Is(err, errEntryOn) {
		t.Errorf("a check while the entry is on: %v", err)
	}

	_, _ = pairAlice(t, r)
	pairLAN(t, r)

	devicesOf := func() string {
		v, err := r.board(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		via := make([]string, 0, len(v.Devices))
		for _, d := range v.Devices {
			via = append(via, d.Transport)
		}

		slices.Sort(via)

		return strings.Join(via, " ")
	}

	must(t, r, CmdLANOff, "")
	wantEntry(t, r, port, StateOff)

	if got := devicesOf(); got != "lan serve" {
		t.Errorf("the devices after off: %s", got)
	}

	must(t, r, CmdLANOn, "")
	port = entryPortOf(t, r)

	must(t, r, CmdLANMake, "")
	wantEntry(t, r, port, StateOff)

	if got := devicesOf(); got != "serve" {
		t.Errorf("the devices after a new certificate: %s", got)
	}

	must(t, r, CmdLANOn, "")
	port = entryPortOf(t, r)

	switchTo(t, r, h, false)
	wantEntry(t, r, port, StateOff)
	switchTo(t, r, h, true)

	if _, on, err := sdkremote.ReadLANSwitch(r.lan.dir); on || err != nil {
		t.Errorf("the switch after the feature went off: %v, %v", on, err)
	}

	must(t, r, CmdLANOn, "")
	port = entryPortOf(t, r)
	must(t, r, CmdLANRemove, "")

	if got := status(t, "127.0.0.1:"+port); got != 0 || r.lan.board().Entry != (LANEntryView{State: StateOff}) {
		t.Errorf("removed: %d, %+v", got, r.lan.board().Entry)
	}

	wantDown(t, h, whyOff, "a new certificate was made", "the remote feature is off", "the certificate was removed")
}

// followsCert renames the Mac and ends the certificate under r's running entry, which opens again after each.
func followsCert(t *testing.T, r *Remote, h *host, m *mac) {
	t.Helper()

	for _, c := range []struct {
		name  string
		ahead time.Duration
		why   error
	}{{"Mac-Studio-2", 0, errLANRenamed}, {"Mac-Studio", 900 * 24 * time.Hour, errLANEnded}} {
		port := entryPortOf(t, r)

		m.set(c.name, c.ahead)

		_, _ = r.lan.refresh(t.Context())

		if e := wantEntry(t, r, port, StateClosed); !e.On || !strings.Contains(e.Why, c.why.Error()) {
			t.Errorf("%v: %+v", c.why, e)
		}

		if events := kinds(t, h.db, sdkremote.KindLANDown); !strings.Contains(string(events[len(events)-1].Payload), c.why.Error()) {
			t.Errorf("%v: the last event %s", c.why, events[len(events)-1].Payload)
		}

		m.set("Mac-Studio", 0)

		_, _ = r.lan.refresh(t.Context())
	}

	entryPortOf(t, r)
}

func TestLANEntryFollowsNetwork(t *testing.T) {
	t.Parallel()

	r, h, _ := newRemote(t, testHost)
	m := fakeMac(r)

	r.lan.entry.checked.Store(m.now().UnixNano())

	for ahead, want := range map[time.Duration]bool{entryFresh - time.Second: true, entryFresh + time.Second: false, -time.Minute: false} {
		m.set("Mac-Studio", ahead)

		if got := r.lan.entry.fresh(); got != want {
			t.Errorf("a connection %s after the last check: %v", ahead, got)
		}
	}

	m.set("Mac-Studio", 0)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		_ = r.run(ctx)
	}()

	must(t, r, CmdLANMake, "")
	must(t, r, CmdLANOn, "")

	port := entryPortOf(t, r)

	m.join("127.0.0.1/8", "a4:0b:c1:12:03:05")

	if e := wantEntry(t, r, port, StateClosed); !e.On || e.Address != "" || !strings.HasPrefix(e.Why, whyMoved) {
		t.Errorf("another network: %+v", e)
	}

	m.join("127.0.0.1/8", homeGateway)

	port = entryPortOf(t, r)

	m.join("127.0.0.1/8", "")

	if e := wantEntry(t, r, port, StateClosed); !e.On || e.Why == "" {
		t.Errorf("no gateway: %+v", e)
	}

	m.join("127.0.0.1/8", homeGateway)
	entryPortOf(t, r)
	m.join("127.0.0.1/16", homeGateway)
	testkit.Eventually(t, "the port opens again on the new subnet", func() bool { return len(kinds(t, h.db, sdkremote.KindLANUp)) == 4 })
	followsCert(t, r, h, m)

	cancel()
	<-done

	again := New(h, &Section{Transport: TransportServe, Addr: freeAddr(t), CLI: testCLI}, filepath.Dir(r.lan.dir))
	fakeMac(again)
	start(t, again)

	port = entryPortOf(t, again)

	if err := os.WriteFile(filepath.Join(again.lan.dir, "entry.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	if e := wantEntry(t, again, port, StateFailed); e.Why == "" || h.problem(problemEntry) == "" {
		t.Errorf("a broken switch: %+v, problem %q", e, h.problem(problemEntry))
	}

	must(t, again, CmdLANOff, "")

	if wantEntry(t, again, port, StateOff).On || h.problem(problemEntry) != "" {
		t.Errorf("off after a broken switch: problem %q", h.problem(problemEntry))
	}
}

func TestLANEntryPortTaken(t *testing.T) {
	t.Parallel()

	r, _, _ := newRemote(t, "")
	start(t, r)
	must(t, r, CmdLANMake, "")

	var lc net.ListenConfig

	ln, err := lc.Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatal(ln.Addr())
	}

	defer ln.Close()

	r.lan.port = addr.Port

	if err = send(t, r, CmdLANOn, ""); err == nil || wantEntry(t, r, "", StateOff).On {
		t.Errorf("on over a taken port: %v", err)
	}
}

func TestLANProblem(t *testing.T) {
	t.Parallel()

	r, h, _ := newRemote(t, "")
	m := fakeMac(r)

	must(t, r, CmdLANMake, "")

	look := func() LANView {
		_, _ = r.lan.refresh(t.Context())

		return r.lan.board()
	}

	if v := look(); h.problem(problemLAN) != "" || v.Expiring {
		t.Errorf("fresh: %q, %+v", h.problem(problemLAN), v)
	}

	m.set("Mac-Studio", 800*24*time.Hour)

	if v := look(); h.problem(problemLAN) == "" || !v.Expiring {
		t.Errorf("ends soon: %q, %+v", h.problem(problemLAN), v)
	}

	m.set("Mac-Studio", 900*24*time.Hour)

	if err := send(t, r, CmdLANCheck, keyDigest()); !errors.Is(err, errLANEnded) {
		t.Errorf("a check on an ended certificate: %v", err)
	}

	m.set("Mac-Studio-2", 0)

	if v := look(); !strings.Contains(h.problem(problemLAN), "mac-studio-2.local") || v.NameNow != "mac-studio-2.local" || v.Name != "mac-studio.local" {
		t.Errorf("renamed: %q, %+v", h.problem(problemLAN), v)
	}

	if err := send(t, r, CmdLANCheck, keyDigest()); !errors.Is(err, errLANRenamed) {
		t.Errorf("a check after the rename: %v", err)
	}

	must(t, r, CmdLANMake, "")

	if v := r.lan.board(); h.problem(problemLAN) != "" || v.Name != "mac-studio-2.local" || v.NameNow != "" {
		t.Errorf("made again: %q, %+v", h.problem(problemLAN), v)
	}

	if err := os.Remove(filepath.Join(r.lan.dir, "leaf.key")); err != nil {
		t.Fatal(err)
	}

	if v := look(); h.problem(problemLAN) == "" || v.Error == "" || v.Made {
		t.Errorf("half a certificate: %q, %+v", h.problem(problemLAN), v)
	}

	must(t, r, CmdLANRemove, "")

	if got := h.problem(problemLAN); got != "" {
		t.Errorf("removed: %q", got)
	}
}

func TestLANInterface(t *testing.T) {
	t.Parallel()

	wifi := sdkremote.LANNet{Name: "en0", Addr: netip.MustParsePrefix("192.168.1.20/24")}
	bridge := sdkremote.LANNet{Name: "bridge100", Addr: netip.MustParsePrefix("192.168.64.1/24")}

	for _, c := range []struct {
		name, configured string
		nets             []sdkremote.LANNet
		source           string
		want, err        string
	}{
		{name: "configured", configured: "bridge100", nets: []sdkremote.LANNet{wifi, bridge}, source: "192.168.1.20", want: "bridge100"},
		{name: "configured is missing", configured: "en7", nets: []sdkremote.LANNet{wifi}, err: "en7"},
		{name: "the only one", nets: []sdkremote.LANNet{wifi}, want: "en0"},
		{name: "several, one has the default route", nets: []sdkremote.LANNet{bridge, wifi}, source: "192.168.1.20", want: "en0"},
		{name: "several, the route goes elsewhere", nets: []sdkremote.LANNet{bridge, wifi}, source: "100.88.3.44", err: "bridge100, en0"},
		{name: "several, no route", nets: []sdkremote.LANNet{bridge, wifi}, err: "remote.lan_interface"},
		{name: "none", err: "private IPv4"},
	} {
		var source netip.Addr
		if c.source != "" {
			source = netip.MustParseAddr(c.source)
		}

		got, err := pickInterface(c.configured, c.nets, source)
		if got.Name != c.want || (err != nil) != (c.err != "") || err != nil && !strings.Contains(err.Error(), c.err) {
			t.Errorf("%s: %q, %v", c.name, got.Name, err)
		}
	}
}

func TestLANStepsSurviveRestart(t *testing.T) {
	t.Parallel()

	r, h, _ := newRemote(t, "")
	start(t, r)
	must(t, r, CmdLANMake, "")

	fail(t, r, openCheck(t, r), "the first check")

	port := openCheck(t, r)
	fail(t, r, port, "the second check")
	fail(t, r, port, "its second try")
	must(t, r, CmdLANCheck, "-")

	run := filepath.Dir(r.lan.dir)
	again := New(h, &Section{Transport: TransportServe, Addr: freeAddr(t), CLI: testCLI}, run)
	fakeMac(again)
	again.lan.restore(t.Context())

	want := map[string]string{"tls": "", "register": "its second try"}

	steps := again.lan.board().Steps
	if len(steps) != len(want) {
		t.Fatalf("steps %+v", steps)
	}

	for _, s := range steps {
		if why, ok := want[s.Step]; !ok || s.Error != why || s.At == 0 {
			t.Errorf("step %+v", s)
		}
	}
}
