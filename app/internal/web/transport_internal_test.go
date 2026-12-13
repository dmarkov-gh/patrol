package web

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/remote"
	"patrol/internal/remote/remotetest"
	"patrol/internal/testkit"
)

// phoneSide is the tailnet entry on one transport as a phone reaches it: rp is the relying party of its passkeys, login
// what its devices are paired as.
type phoneSide struct {
	t         remote.Transport
	rp, login string
	refuse    remote.Refuse
	sent      byte
}

func serveSide() *phoneSide {
	return &phoneSide{t: remote.ServeTransport(tailnetHost), rp: tailnetHost, login: phoneLogin, refuse: remote.ServeRefusal(tailnetHost)}
}

// lanSide is the LAN entry of a Mac at 192.168.1.20.
func lanSide() *phoneSide {
	const name = "mac-studio.local"

	side := &remote.LANSide{Cert: &remote.LANCert{Name: name}, Port: 7443, Net: netip.MustParsePrefix("192.168.1.0/24"),
		Own: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("192.168.1.20")}, nil }}

	return &phoneSide{t: remote.LANTransport(side.Host()), rp: name, refuse: side.Refuse}
}

// named gives an answer of a passkey the relying party of the side.
func (p *phoneSide) named(parts *remotetest.Parts) { parts.RP = p.rp }

// phone is a request from a phone on the side, with the headers of serve on serve alone; on the LAN each comes from
// another address, below the cap of refusals recorded per address.
func (p *phoneSide) phone(t *testing.T, method, target string, form url.Values, cookies ...*http.Cookie) *http.Request {
	t.Helper()

	req := phone(t, method, target, form, cookies...)
	req.Host = p.t.Host

	if method == http.MethodPost {
		req.Header.Set("Origin", "https://"+p.t.Host)
	}

	if p.t.Name != remote.TransportServe {
		for _, h := range []string{"X-Forwarded-Proto", "X-Forwarded-For", "Tailscale-User-Login"} {
			req.Header.Del(h)
		}

		p.sent = (p.sent + 1) % 200
		req.TLS = &tls.ConnectionState{}
		req.RemoteAddr = netip.AddrPortFrom(netip.AddrFrom4([4]byte{192, 168, 1, 30 + p.sent}), 50000).String()
	}

	return req
}

func (p *phoneSide) send(s *Server, req *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.TailnetHandler(p.t.Name, p.refuse).ServeHTTP(w, req)

	return w
}

func deviceOfToken(token string) *http.Cookie {
	return &http.Cookie{Name: deviceCookie, Value: token} //nolint:gosec // a request cookie
}

// pairAcross pairs a phone on own, trying its key and pending secret on foreign before each use, and answers the device
// token.
func pairAcross(t *testing.T, s *Server, own, foreign *phoneSide) string {
	t.Helper()

	start := decode(t, desk(t, s, pairPath, url.Values{"transport": {string(own.t.Name)}}))

	key, ok := strings.CutPrefix(start.URL, "https://"+own.t.Host+"/patrol#pair=")
	if !ok {
		t.Fatalf("%s: pair url %q", own.t.Name, start.URL)
	}

	claim := func(side *phoneSide) *httptest.ResponseRecorder {
		return side.send(s, side.phone(t, http.MethodPost, claimPath, url.Values{"key": {key}}))
	}

	if w := claim(foreign); w.Code != http.StatusForbidden || len(w.Result().Cookies()) > 0 {
		t.Errorf("the key of %s on %s: %d", own.t.Name, foreign.t.Name, w.Code)
	}

	w := claim(own)
	pending, code := cookieOf(w, claimCookie), decode(t, w).Code

	if pending == nil {
		t.Fatalf("%s: claim %d %q", own.t.Name, w.Code, w.Body.String())
	}

	v, _ := s.tail.devices.View(t.Context())
	if v.Pairing.Claim == nil || v.Pairing.Claim.Login != own.login || v.Pairing.Claim.Node == "" {
		t.Fatalf("%s: pairing %+v", own.t.Name, v.Pairing)
	}

	if w = desk(t, s, approvePath, url.Values{"claim": {v.Pairing.Claim.ID}, "code": {code}}); w.Code != http.StatusOK {
		t.Fatalf("%s: approve %d %s", own.t.Name, w.Code, w.Body.String())
	}

	poll := func(side *phoneSide) *httptest.ResponseRecorder {
		return side.send(s, side.phone(t, http.MethodPost, pollPath, nil, pending))
	}

	if w = poll(foreign); cookieOf(w, deviceCookie) != nil || decode(t, w).State != remote.PollGone {
		t.Errorf("the pending secret of %s on %s: %q", own.t.Name, foreign.t.Name, w.Body.String())
	}

	w = poll(own)

	dev := cookieOf(w, deviceCookie)
	if !hostCookie(dev, int(own.t.Life.Seconds())) {
		t.Fatalf("%s: poll %q, cookie %+v", own.t.Name, w.Body.String(), dev)
	}

	return dev.Value
}

func TestSecondTransportGetsThePhoneFilters(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	serve, lan := serveSide(), lanSide()

	rig.s.SetTransport(lan.t)
	rig.s.SetModules([]features.Command{features.PageCommand("local"),
		features.PageCommand(cmdDeliveryRead, features.Field("ids", features.ArgIDs)).OnTailnet()},
		[]features.BoardSection{{Key: "rules", Routes: []string{"tasks"}}, {Key: leadersKey, Routes: []string{pocketRoute}}})

	tokens := map[remote.TransportName]string{
		serve.t.Name: pairAcross(t, rig.s, serve, lan), lan.t.Name: pairAcross(t, rig.s, lan, serve),
	}

	rig.crossTokens(t, tokens, serve, lan)
	rig.crossTokens(t, tokens, lan, serve)

	rig.side = lan
	token := tokens[lan.t.Name]

	rig.filterRoutes(t, token)
	rig.filterPosts(t, token)
	rig.filterStream(t, token)
	rig.filterLimit(t, token)
	rig.forgetsItself(t, token)
	rig.shorterLife(t, serve)
	rig.unregistered(t, serve)
}

// TestLANTransportReplaced turns the LAN entry on, off and on again under requests, with no tailnet host.
func TestLANTransportReplaced(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	rig.s.SetTransport(remote.ServeTransport(""))

	cert, err := remote.LANMake(t.TempDir(), "mac-studio.local", time.Now())
	if err != nil {
		t.Fatal(err)
	}

	ca, err := x509.ParseCertificate(cert.CA)
	if err != nil {
		t.Fatal(err)
	}

	roots := x509.NewCertPool()
	roots.AddCert(ca)

	const token = "tok-lan"

	addDevice(t, rig.db, token, time.Hour, 0, false)

	if _, err = rig.db.ExecContext(t.Context(), `UPDATE remote_devices SET transport = 'lan', login = '' WHERE token_hash = ?`,
		remote.Hash(token)); err != nil {
		t.Fatal(err)
	}

	var pageToken string

	for round := range 2 {
		var lc net.ListenConfig

		ln, err := lc.Listen(t.Context(), "tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithCancel(t.Context())
		t.Cleanup(cancel)

		side := &remote.LANSide{Cert: cert, Port: 7443, Net: netip.MustParsePrefix("127.0.0.0/8"),
			Own: func() ([]netip.Addr, error) { return nil, nil }}
		served := make(chan error, 1)

		go func() { served <- rig.s.ServeLAN(ctx, ln, side) }()

		testkit.Eventually(t, "the transport with a host", func() bool { return rig.s.tail.via(remote.TransportLAN).Host != "" })

		if round == 0 {
			pageToken = rig.s.TailnetToken(remote.TransportLAN)
		}

		client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13},
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer

				return d.DialContext(ctx, "tcp4", ln.Addr().String())
			}}}

		get := func(path string) *http.Response {
			req, rerr := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+side.Host()+path, http.NoBody)
			if rerr != nil {
				t.Fatal(rerr)
			}

			req.AddCookie(deviceOfToken(token))

			resp, rerr := client.Do(req)
			if rerr != nil {
				t.Fatal(rerr)
			}

			t.Cleanup(func() { _ = resp.Body.Close() })

			return resp
		}

		if body, _ := io.ReadAll(get("/patrol").Body); pageToken == "" || !strings.Contains(string(body), pageToken) {
			t.Errorf("round %d: the page holds no token of the first round", round)
		}

		stream := bufio.NewReader(get("/patrol/api/stream").Body)
		if _, err = stream.ReadString('\n'); err != nil {
			t.Fatalf("round %d: stream: %v", round, err)
		}

		if a := decode(t, desk(t, rig.s, pairPath, url.Values{"transport": {"lan"}})); !strings.HasPrefix(a.URL, "https://"+side.Host()+"/") {
			t.Errorf("round %d: a pairing while on: %+v", round, a)
		}

		cancel()

		if err = <-served; err != nil {
			t.Errorf("round %d: serve: %v", round, err)
		}

		_, _ = io.Copy(io.Discard, stream)

		if w := desk(t, rig.s, pairPath, url.Values{"transport": {"lan"}}); w.Code != http.StatusConflict {
			t.Errorf("round %d: a pairing while off: %d", round, w.Code)
		}

		rig.cancelsClosed(t)
	}
}

// cancelsClosed cancels the pairing that outlived its entry.
func (rig *phoneRig) cancelsClosed(t *testing.T) {
	t.Helper()

	if v, err := rig.s.tail.devices.View(t.Context()); err != nil || !v.Pairing.Open {
		t.Errorf("the pairing after the entry closed: %+v, %v", v.Pairing, err)
	}

	w := desk(t, rig.s, cancelPath, url.Values{})
	if v, err := rig.s.tail.devices.View(t.Context()); w.Code != http.StatusOK || err != nil || v.Pairing.Open {
		t.Errorf("a cancel while off: %d, %+v, %v", w.Code, v.Pairing, err)
	}
}

// TestLANRefusalsCapped scans the LAN entry from one address, then from many, then has a paired phone refused.
func TestLANRefusalsCapped(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	lan := lanSide()
	rig.s.SetTransport(lan.t)

	token := pairAcross(t, rig.s, lan, serveSide())

	// Pairing spent some of the strangers' total.
	rig.s.tail.refusals = remote.NewRefusalCap(time.Now)
	rig.j.events = nil

	refused := func() (n int) {
		for i := range rig.j.events {
			if rig.j.events[i].Kind == remote.KindRefused {
				n++
			}
		}

		return n
	}

	scan := func(from string) {
		req := lan.phone(t, http.MethodGet, "/patrol", nil)
		req.Host, req.RemoteAddr = "evil.example", from+":50000"

		if w := lan.send(rig.s, req); w.Code != http.StatusForbidden {
			t.Fatalf("a scan from %s: %d", from, w.Code)
		}
	}

	for range 20 {
		scan("192.168.1.250")
	}

	if n := refused(); n != 5 {
		t.Errorf("one address: %d events, want 5", n)
	}

	for i := range 200 {
		scan("192.168.1." + strconv.Itoa(30+i))
	}

	if n := refused(); n != 50 {
		t.Errorf("many addresses: %d events, want 50", n)
	}

	form := url.Values{"t": {rig.s.TailnetToken(lan.t.Name)}, "args": {`{"ids":[4]}`}}
	if w := lan.send(rig.s, lan.phone(t, http.MethodPost, "/patrol/"+cmdDeliveryRead, form, deviceOfToken(token))); w.Code != http.StatusForbidden {
		t.Errorf("a paired phone without a passkey: %d", w.Code)
	}

	if n := refused(); n != 51 {
		t.Errorf("a paired phone after the scan: %d events, want 51", n)
	}

	rig.wantRefused(t, remote.RefusedNoPasskey)
}

// deadlineRecorder keeps the last deadlines a handler sets.
type deadlineRecorder struct {
	*httptest.ResponseRecorder

	read, write *time.Time
}

func (d *deadlineRecorder) SetReadDeadline(at time.Time) error {
	d.read = &at

	return nil
}

func (d *deadlineRecorder) SetWriteDeadline(at time.Time) error {
	d.write = &at

	return nil
}

func TestLANDeadlines(t *testing.T) {
	t.Parallel()

	rig := phoneSeeded(t)
	lan, serve := lanSide(), serveSide()
	rig.s.SetTransport(lan.t)

	token := pairAcross(t, rig.s, lan, serve)
	ask := func(side *phoneSide, method, path string, cookies ...*http.Cookie) *deadlineRecorder {
		w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		rig.s.TailnetHandler(side.t.Name, side.refuse).ServeHTTP(w, side.phone(t, method, path, url.Values{"key": {"k"}}, cookies...))

		return w
	}

	foreign := lan.phone(t, http.MethodPost, claimPath, url.Values{"key": {"k"}})
	foreign.Host = "evil.example"
	refused := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	rig.s.TailnetHandler(lan.t.Name, lan.refuse).ServeHTTP(refused, foreign)

	for name, w := range map[string]*deadlineRecorder{
		"a stranger's page": ask(lan, http.MethodGet, "/patrol"), "a stranger's claim": ask(lan, http.MethodPost, claimPath),
		"a foreign host": refused,
	} {
		if w.write == nil || w.write.IsZero() || w.read == nil || w.read.IsZero() {
			t.Errorf("%s: read %v, write %v", name, w.read, w.write)
		}
	}

	if w := ask(lan, http.MethodGet, "/patrol", deviceOfToken(token)); w.write == nil || !w.write.IsZero() {
		t.Errorf("a paired phone: write %v", w.write)
	}

	if w := ask(serve, http.MethodGet, "/patrol"); w.write != nil || w.read != nil {
		t.Errorf("serve: read %v, write %v", w.read, w.write)
	}
}

// crossTokens tries the device token and the page token of foreign on own.
func (rig *phoneRig) crossTokens(t *testing.T, tokens map[remote.TransportName]string, own, foreign *phoneSide) {
	t.Helper()

	mine, theirs := deviceOfToken(tokens[own.t.Name]), deviceOfToken(tokens[foreign.t.Name])

	if w := own.send(rig.s, own.phone(t, http.MethodGet, "/patrol/api/stream", nil, theirs)); w.Code != http.StatusForbidden {
		t.Errorf("a device token of %s on %s: %d", foreign.t.Name, own.t.Name, w.Code)
	}

	rig.wantRefused(t, remote.RefusedTransport)

	page := func(side *phoneSide) string {
		return side.send(rig.s, side.phone(t, http.MethodGet, "/patrol", nil, deviceOfToken(tokens[side.t.Name]))).Body.String()
	}

	ownPage, foreignPage := rig.s.TailnetToken(own.t.Name), rig.s.TailnetToken(foreign.t.Name)
	if body := page(own); ownPage == foreignPage || !strings.Contains(body, ownPage) || strings.Contains(body, foreignPage) {
		t.Errorf("the page on %s holds a page token not its own", own.t.Name)
	}

	for _, stale := range []string{foreignPage, rig.s.token, ""} {
		req := own.phone(t, http.MethodPost, forgetPath, url.Values{"t": {stale}}, mine)
		if w := own.send(rig.s, req); w.Code != http.StatusForbidden {
			t.Errorf("a foreign page token on %s: %d", own.t.Name, w.Code)
		}
	}
}

func (rig *phoneRig) filterRoutes(t *testing.T, token string) {
	t.Helper()

	wildcard := regexp.MustCompile(`\{[^}]+\}`)
	paths := []string{"POST /patrol/local", "POST /patrol/unknown"}

	for _, rt := range rig.s.routes() {
		if rt.pattern != commandRoute && !rt.entries.Serves(features.EntryTailnet) {
			paths = append(paths, wildcard.ReplaceAllString(rt.pattern, "1"))
		}
	}

	for _, p := range paths {
		method, path, _ := strings.Cut(p, " ")
		form := url.Values{"t": {rig.s.TailnetToken(rig.side.t.Name)}}

		if w := rig.side.send(rig.s, rig.side.phone(t, method, path, form, deviceOfToken(token))); !refusedEntry(w) {
			t.Errorf("%s: %d %q", p, w.Code, w.Body.String())
		}
	}

	if w := rig.side.send(rig.s, rig.side.phone(t, http.MethodGet, "/patrol/api/stream", nil)); w.Code != http.StatusForbidden {
		t.Errorf("a stream without a device: %d", w.Code)
	}

	rig.wantRefused(t, remote.RefusedPaired)
}

// filterPosts registers the passkey of token and tries an action without each of what it needs.
func (rig *phoneRig) filterPosts(t *testing.T, token string) {
	t.Helper()

	path, read := "/patrol/"+cmdDeliveryRead, url.Values{"args": {`{"ids":[4]}`}}
	pageToken := rig.s.TailnetToken(rig.side.t.Name)

	if w := rig.unsigned(t, token, path, read); w.Code != http.StatusForbidden {
		t.Errorf("no passkey: %d", w.Code)
	}

	rig.wantRefused(t, remote.RefusedNoPasskey)

	rig.keys[token] = remotetest.NewKey(t)
	if w := rig.register(t, token, func(url.Values) {}); w.Code != http.StatusOK {
		t.Fatalf("register: %d %q", w.Code, w.Body.String())
	}

	if w := rig.unsigned(t, token, path, read); w.Code != http.StatusForbidden {
		t.Errorf("unsigned: %d", w.Code)
	}

	rig.wantRefused(t, remote.RefusedPasskey)

	signed := func() *http.Request {
		challenge, _ := rig.challenge(t, token, path, read)
		form := rig.signed(t, token, challenge, read)
		form.Set("t", pageToken)

		return rig.side.phone(t, http.MethodPost, path, form, deviceOfToken(token))
	}

	for _, c := range []struct{ header, value string }{
		{"Origin", "https://" + tailnetHost}, {"Origin", "https://" + rig.side.rp}, {"Origin", ""},
		{"Content-Type", "multipart/form-data; boundary=x"},
	} {
		req := signed()
		req.Header.Set(c.header, c.value)

		if w := rig.side.send(rig.s, req); w.Code != http.StatusForbidden || len(rig.ran) > 0 {
			t.Errorf("%s %q: %d, ran %q", c.header, c.value, w.Code, rig.ran)
		}
	}

	rig.wantRefused(t, remote.RefusedAction)

	if w := rig.side.send(rig.s, signed()); w.Code != http.StatusOK || len(rig.ran) != 1 {
		t.Errorf("signed: %d %q, ran %q", w.Code, w.Body.String(), rig.ran)
	}
}

func (rig *phoneRig) filterStream(t *testing.T, token string) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	req := rig.side.phone(t, http.MethodGet, "/patrol/api/stream?route=tasks", nil, deviceOfToken(token)).WithContext(ctx)
	out, done := &syncRecorder{}, make(chan struct{})

	go func() {
		defer close(done)

		rig.s.TailnetHandler(rig.side.t.Name, rig.side.refuse).ServeHTTP(out, req)
	}()

	testkit.Eventually(t, "the stream's first frame", func() bool { return strings.Contains(out.String(), "data: ") })
	cancel()
	<-done

	keys := firstFrame(t, out.String())
	if got := string(keys[routesKey]); got != `["pocket"]` || keys["token"] != nil || keys["rules"] != nil {
		t.Errorf("the stream reads %s: %s", got, out.String())
	}
}

func (rig *phoneRig) filterLimit(t *testing.T, token string) {
	t.Helper()

	now := time.Now().Add(24 * time.Hour)

	rig.clock(func() time.Time { return now })

	for i := range phoneActs + 1 {
		want := http.StatusOK
		if i == phoneActs {
			want = http.StatusTooManyRequests
		}

		if w := rig.post(t, token, "/patrol/"+cmdDeliveryRead, url.Values{"args": {`{"ids":[4]}`}}); w.Code != want {
			t.Errorf("action %d: %d %q", i+1, w.Code, w.Body.String())
		}
	}

	rig.wantRefused(t, remote.RefusedLimit)
}

// forgetsItself has the phone of token forget itself while it names another device.
func (rig *phoneRig) forgetsItself(t *testing.T, token string) {
	t.Helper()

	before, _ := rig.s.tail.devices.View(t.Context())
	form := url.Values{"id": {strconv.FormatInt(before.Devices[0].ID, 10)}}

	if w := rig.unsigned(t, token, forgetPath, form); w.Code != http.StatusOK {
		t.Fatalf("forget: %d %q", w.Code, w.Body.String())
	}

	after, _ := rig.s.tail.devices.View(t.Context())
	if len(after.Devices) != len(before.Devices)-1 || after.Devices[0].ID != before.Devices[0].ID {
		t.Errorf("devices after forget: %+v", after.Devices)
	}

	if w := rig.side.send(rig.s, rig.side.phone(t, http.MethodGet, "/patrol/api/stream", nil, deviceOfToken(token))); w.Code != http.StatusForbidden {
		t.Errorf("the forgotten phone: %d", w.Code)
	}

	rig.wantRefused(t, remote.RefusedRevoked)
}

// shorterLife ages a phone of each side past the life of rig's side alone.
func (rig *phoneRig) shorterLife(t *testing.T, serve *phoneSide) {
	t.Helper()

	for _, side := range []*phoneSide{serve, rig.side} {
		token := "tok-aged-" + string(side.t.Name)
		addDevice(t, rig.db, token, rig.side.t.Life+time.Minute, 0, false)

		if _, err := rig.db.ExecContext(t.Context(), `UPDATE remote_devices SET transport = ?, login = ? WHERE token_hash = ?`,
			side.t.Name, side.login, remote.Hash(token)); err != nil {
			t.Fatal(err)
		}

		w := side.send(rig.s, side.phone(t, http.MethodGet, "/patrol", nil, deviceOfToken(token)))
		if paired := strings.Contains(w.Body.String(), `name="patrol-token"`); paired != (side.t.Name == serve.t.Name) {
			t.Errorf("%s: a phone of %s is paired %v", side.t.Name, rig.side.t.Life, paired)
		}
	}
}

// unregistered tries a transport patrol does not know and one without a host: on the entry and at a pairing's start.
func (rig *phoneRig) unregistered(t *testing.T, serve *phoneSide) {
	t.Helper()

	unknown, bare := *rig.side, *rig.side
	unknown.t.Name, bare.t.Name, bare.t.Host = "unknown", "bare", ""
	bare.refuse = func(*http.Request) string { return "" }

	rig.s.SetTransport(bare.t)

	for _, side := range []*phoneSide{&unknown, &bare} {
		for _, rt := range []string{"GET /patrol", "POST " + claimPath, "GET /patrol/api/stream"} {
			method, path, _ := strings.Cut(rt, " ")
			if w := side.send(rig.s, side.phone(t, method, path, nil, deviceOfToken(phoneToken))); w.Code != http.StatusForbidden {
				t.Errorf("%s on %s: %d", rt, side.t.Name, w.Code)
			}

			rig.wantRefused(t, remote.RefusedTransport)
		}

		w := desk(t, rig.s, pairPath, url.Values{"transport": {string(side.t.Name)}})
		if a := decode(t, w); w.Code != http.StatusConflict || a.URL != "" {
			t.Errorf("a pairing on %s: %d %+v", side.t.Name, w.Code, a)
		}
	}

	if a := decode(t, desk(t, rig.s, pairPath, url.Values{})); !strings.HasPrefix(a.URL, "https://"+serve.t.Host+"/") {
		t.Errorf("a pairing without a transport: %q", a.URL)
	}
}
