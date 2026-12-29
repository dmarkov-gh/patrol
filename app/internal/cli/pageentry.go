package cli

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"patrol/internal/app"
	"patrol/internal/gate"
	"patrol/internal/journal"
	"patrol/internal/preview"
	"patrol/internal/remote"
	"patrol/internal/security"
	"patrol/internal/web"
)

const areaGate = "gate"

// pageEntries are the entries of a's page; it adds to env what the session gate refuses of those for a phone.
func pageEntries(a *app.App, env *gate.Env) ([]security.Entry, error) {
	host, addr, lanPort, err := app.RemoteGate(a.Config)
	if err != nil {
		return nil, err
	}

	hosts, ports := remoteGate(host, addr)

	lanHosts, lanPorts, err := lanGate(lanDirOf(a.Paths.Run), lanPort, remote.OwnAddrs)
	if err != nil {
		return nil, err
	}

	env.WebHosts = append(append(env.WebHosts, hosts...), lanHosts...)
	env.WebPorts = append(append(env.WebPorts, ports...), lanPorts...)

	lanAddr, err := lanAddrOf(lanDirOf(a.Paths.Run), lanPort, remote.LANNets)
	if err != nil {
		return nil, err
	}

	return []security.Entry{loopbackEntry(a.Web.Addr()), viewEntry(a.Web.Addr()), remoteEntry(addr, host, hosts),
		lanEntry(lanAddr, lanDirOf(a.Paths.Run), lanPort, lanHosts)}, nil
}

// loopbackEntry is the page's own listener at addr.
func loopbackEntry(addr string) security.Entry {
	return security.Entry{
		Name: "loopback", Addr: addr, Host: addr,
		Twin: func() (*security.Twin, error) {
			s, err := twinPage(addr)
			if err != nil {
				return nil, err
			}

			return keyedTwin(&security.Twin{Handler: s.Handler(), KeyURL: s.KeyURL("http://" + addr + "/patrol")}), nil
		},
	}
}

// viewEntry is the read-only view of the page at addr.
func viewEntry(addr string) security.Entry {
	view := web.Offset(addr, preview.PageViewPort)

	return security.Entry{
		Name: "view", Addr: view, Host: view, ReadOnly: true,
		Twin: func() (*security.Twin, error) {
			s, err := twinPage(addr)
			if err != nil {
				return nil, err
			}

			s.OnDashboard(func(web.Want) web.Dashboard { return web.Dashboard{} }, func(string, string, string) {})

			err = s.SetView(view)
			if err != nil {
				return nil, err
			}

			key, err := s.ViewKeyURL()
			if err != nil {
				return nil, err
			}

			return keyedTwin(&security.Twin{Handler: s.ViewHandler(), KeyURL: key, Main: s.Handler(),
				MainKeyURL: s.KeyURL(web.PageURL(addr))}), nil
		},
	}
}

// keyedTwin is tw with the page's own key exchange.
func keyedTwin(tw *security.Twin) *security.Twin {
	tw.OpenPath, tw.KeyHeader, tw.CredentialHeader = web.OpenPath, web.KeyHeader, web.CredentialHeader

	return tw
}

// remoteEntry is the tailnet entry serve forwards host to on addr; names are what the session gate refuses for it.
// While host is empty it has no address and its twin guards a name no tailnet has.
func remoteEntry(addr, host string, names []string) security.Entry {
	e := security.Entry{Name: "tailnet", Host: host, HTTPS: true, Tailnet: true, Names: names}
	if host == "" {
		e.Host = "tailnet.invalid"
	} else {
		e.Addr = addr
	}

	p := &phoneTwin{via: remote.ServeTransport(e.Host), refuse: remote.ServeRefusal(e.Host), dress: func(r *http.Request) {
		r.Header.Set("X-Forwarded-Proto", "https")
	}}
	e.Twin = p.twin

	login := func(r *http.Request) { r.Header.Set(loginHeader, twinLogin) }

	e.Checks = []security.Check{
		p.check("remote-login", "the tailnet entry answers 403 to a request without a Tailscale login", remote.RefusedLogin, "", nil),
		p.check("remote-funnel", "the tailnet entry answers 403 to a Funnel request", remote.RefusedFunnel, "", func(r *http.Request) {
			login(r)
			r.Header.Set("Tailscale-Funnel-Request", "?1")
		}),
		p.check("remote-revoked", "the tailnet entry answers 403 to a forgotten device's token", remote.RefusedRevoked, twinRevoked, login),
		p.check("remote-expired", "the tailnet entry answers 403 to a device token past its 30 days", remote.RefusedExpired, twinExpired, login),
		p.check("remote-desktop", "the tailnet entry answers 403 to a desktop device's token", remote.RefusedKind, twinDesktop, login),
		p.passkeyCheck("remote-passkey", "the tailnet entry answers 403 to an action without a passkey assertion", twinPasskey, twinPhone, login),
	}

	return e
}

// lanAddrOf is the address the LAN entry whose switch is saved in dir listens on now, "" while it is off, its switch does
// not read or its interface has no private address.
func lanAddrOf(dir string, port int, nets func() ([]remote.LANNet, error)) (string, error) {
	sw, on, err := remote.ReadLANSwitch(dir)
	if err != nil || !on {
		return "", nil //nolint:nilerr // the entry stays closed over a switch that does not read
	}

	all, err := nets()
	if err != nil {
		return "", err
	}

	for _, n := range all {
		if n.Name == sw.Interface {
			return net.JoinHostPort(n.Addr.Addr().String(), strconv.Itoa(port)), nil
		}
	}

	return "", nil
}

// lanEntry is the LAN entry on addr, "" while it is off, with the certificate in dir; names are what the session gate
// refuses for it. Its twin stands on a network of its own, and without a certificate guards a name no Mac has.
func lanEntry(addr, dir string, port int, names []string) security.Entry {
	name, err := remote.LANName(dir)
	if err != nil {
		name = "mac.invalid"
	}

	side := &remote.LANSide{Cert: &remote.LANCert{Name: name}, Port: port, Net: netip.MustParsePrefix(twinLAN),
		Own: func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr(twinMac)}, nil }}

	from := func(addr string) func(*http.Request) {
		return func(r *http.Request) { r.RemoteAddr = net.JoinHostPort(addr, "50000") }
	}

	p := &phoneTwin{via: remote.LANTransport(side.Host()), refuse: side.Refuse, dress: func(r *http.Request) {
		r.TLS = &tls.ConnectionState{}
		from(twinNeighbour)(r)
	}}

	e := security.Entry{Name: "lan", Addr: addr, Host: side.Host(), HTTPS: true, Tailnet: true, LAN: true, Twin: p.twin, Dress: p.dress,
		Names: append([]string{net.JoinHostPort("localhost", strconv.Itoa(port))}, names...)}

	e.Checks = []security.Check{
		p.check("remote-lan-plain", "the LAN entry answers 403 to a request without TLS", remote.RefusedProto, twinLANPhone,
			func(r *http.Request) { r.TLS = nil }),
		p.check("remote-lan-host", "the LAN entry answers 403 to a foreign Host", remote.RefusedHost, twinLANPhone,
			func(r *http.Request) { r.Host = name }),
		p.check("remote-lan-origin", "the LAN entry answers 403 to a write from a foreign Origin", remote.RefusedOrigin, twinLANPhone,
			func(r *http.Request) {
				r.Method = http.MethodPost
				r.Header.Set("Origin", "https://"+name)
			}),
		p.check("remote-lan-own", "the LAN entry answers 403 to this Mac's own address", remote.RefusedOwn, twinLANPhone, from(twinMac)),
		p.check("remote-lan-subnet", "the LAN entry answers 403 to an address of another network, whatever a forwarded header says",
			remote.RefusedAddress, twinLANPhone, func(r *http.Request) {
				from("10.0.1.2")(r)
				r.Header.Set("X-Forwarded-For", twinNeighbour)
				r.Header.Set(loginHeader, twinLogin)
			}),
		p.check("remote-lan-device", "the LAN entry answers 403 to the token of a phone paired on the tailnet", remote.RefusedTransport,
			twinPhone, nil),
		p.check("remote-lan-expired", "the LAN entry answers 403 to a device token past its 7 days", remote.RefusedExpired, twinLANExpired, nil),
		p.passkeyCheck("remote-lan-passkey", "the LAN entry answers 403 to an action without a passkey assertion", twinLANKeyed, twinLANPhone,
			nil),
	}

	return e
}

const (
	loginHeader = "Tailscale-User-Login"
	twinLogin   = "user@tailnet.invalid"
	twinRevoked = "twin-revoked-token"
	twinExpired = "twin-expired-token"
	twinDesktop = "twin-desktop-token"
	twinPhone   = "twin-phone-token"
	twinPasskey = "twin-passkey-token"

	twinLANPhone   = "twin-lan-phone-token"
	twinLANExpired = "twin-lan-expired-token"
	twinLANKeyed   = "twin-lan-keyed-token"

	twinLAN       = "10.0.0.0/24"
	twinMac       = "10.0.0.1"
	twinNeighbour = "10.0.0.2"

	twinDesktopID = 2
	twinPhoneID   = 3
	twinPasskeyID = 4

	twinDeviceCookie = "__Host-patrol-device"
)

// twinDevices holds a forgotten device of twinLogin, a live desktop one and, on each transport, one past its life and two
// live phones, one of them with a passkey; it adds and forgets none.
type twinDevices struct{}

func (twinDevices) Add(context.Context, *remote.Device, string, *journal.Event) (int64, error) {
	return 0, errTwinDevices
}

func (twinDevices) ByHash(_ context.Context, hash string) (remote.Device, bool, error) {
	now := time.Now().Unix()
	serve := remote.Device{ID: 1, Kind: remote.DevicePhone, Transport: remote.TransportServe, Login: twinLogin, Created: now, LastSeen: now}
	lan := remote.Device{ID: 1, Kind: remote.DevicePhone, Transport: remote.TransportLAN, Created: now, LastSeen: now}

	aged := func(d remote.Device, life time.Duration) remote.Device {
		d.Created = now - int64((life + time.Hour).Seconds())

		return d
	}
	live := func(d remote.Device) remote.Device {
		d.ID = twinPhoneID

		return d
	}
	signed := func(d remote.Device) remote.Device {
		d.ID, d.Credential, d.PublicKey = twinPasskeyID, []byte("twin-credential"), []byte("twin-key")

		return d
	}

	revoked := serve
	revoked.Revoked = now

	d, ok := map[string]remote.Device{
		remote.Hash(twinRevoked): revoked,
		remote.Hash(twinDesktop): {ID: twinDesktopID, Kind: remote.DeviceDesktop, Created: now, LastSeen: now},
		remote.Hash(twinExpired): aged(serve, remote.DeviceLife), remote.Hash(twinLANExpired): aged(lan, remote.LANLife),
		remote.Hash(twinPhone): live(serve), remote.Hash(twinLANPhone): live(lan),
		remote.Hash(twinPasskey): signed(serve), remote.Hash(twinLANKeyed): signed(lan),
	}[hash]

	return d, ok, nil
}

func (twinDevices) Touch(context.Context, int64, int64) error     { return nil }
func (twinDevices) List(context.Context) ([]remote.Device, error) { return nil, nil }
func (twinDevices) SetPasskey(context.Context, int64, int64, []byte, []byte, *journal.Event) (bool, error) {
	return false, errTwinDevices
}

func (twinDevices) Revoke(context.Context, int64, int64, *journal.Event) (bool, error) {
	return false, nil
}

var errTwinDevices = errors.New("the twin pairs no device")

// phoneTwin is the page with the twin's devices on an entry for a phone; dress makes a request look like one the entry's
// own phone sends.
type phoneTwin struct {
	via    remote.Transport
	refuse remote.Refuse
	dress  func(*http.Request)
}

func (p *phoneTwin) page() (*web.Server, error) {
	s, err := twinPage(twinAddr)
	if err != nil {
		return nil, err
	}

	s.SetDevices(remote.NewDevices(twinDevices{}, func(context.Context, *journal.Event) {}, func() {}, time.Now), p.via)

	return s, nil
}

func (p *phoneTwin) twin() (*security.Twin, error) {
	s, err := p.page()
	if err != nil {
		return nil, err
	}

	return keyedTwin(&security.Twin{Handler: s.TailnetHandler(p.via.Name, p.refuse), KeyURL: s.KeyURL("http://" + twinAddr + "/patrol"),
		Desktop: s.Handler()}), nil
}

// twinAddr is the desktop address of a phone's twin, which nothing listens on.
const twinAddr = "127.0.0.1:1"

func twinPage(addr string) (*web.Server, error) {
	s, err := web.New(&web.Config{Addr: addr}, nil)
	if err != nil {
		return nil, fmt.Errorf("page: %w", err)
	}

	return s, nil
}

// request is one of the entry's own phone, edited by edit and with the device cookie of token when it is set.
func (p *phoneTwin) request(ctx context.Context, method, path, body, token string, edit func(*http.Request)) *http.Request {
	req := httptest.NewRequestWithContext(ctx, method, path, strings.NewReader(body))
	req.Host = p.via.Host
	p.dress(req)

	if edit != nil {
		edit(req)
	}

	if token != "" {
		req.AddCookie(&http.Cookie{Name: twinDeviceCookie, Value: token}) //nolint:gosec // a request cookie
	}

	return req
}

// check is id, which says the entry refuses for reason a stream asked for by the phone of token, edited by edit.
func (p *phoneTwin) check(id, what, reason, token string, edit func(*http.Request)) security.Check {
	return security.Check{ID: id, Area: areaGate, What: what, Run: func(ctx context.Context, _ *security.Env) error {
		s, err := p.page()
		if err != nil {
			return err
		}

		rec := httptest.NewRecorder()
		s.TailnetHandler(p.via.Name, p.refuse).ServeHTTP(rec, p.request(ctx, http.MethodGet, "/patrol/api/stream", "", token, edit))

		if cookies := len(rec.Result().Cookies()); rec.Code != http.StatusForbidden || strings.TrimSpace(rec.Body.String()) != reason || cookies > 0 {
			return fmt.Errorf("answered %d %q with %d cookies, want 403 %q", rec.Code, rec.Body.String(), cookies, reason)
		}

		return nil
	}}
}

// passkeyCheck is id, which says the entry refuses an unsigned action of the phone of signed, which has a passkey, and of
// the phone of bare, which has none.
func (p *phoneTwin) passkeyCheck(id, what, signed, bare string, edit func(*http.Request)) security.Check {
	return security.Check{ID: id, Area: areaGate, What: what, Run: func(ctx context.Context, _ *security.Env) error {
		return errors.Join(p.actionRefused(ctx, remote.ErrPasskey, signed, edit), p.actionRefused(ctx, remote.ErrNoPasskey, bare, edit))
	}}
}

// actionRefused says the entry refuses for want an answer to an ask, posted from its own page by the phone of token
// without a passkey assertion.
func (p *phoneTwin) actionRefused(ctx context.Context, want error, token string, edit func(*http.Request)) error {
	s, err := p.page()
	if err != nil {
		return err
	}

	form := url.Values{remote.FieldPageToken: {s.TailnetToken(p.via.Name)}}.Encode()
	req := p.request(ctx, http.MethodPost, "/patrol/api/ask/1", form, token, edit)
	req.Header.Set("Origin", "https://"+p.via.Host)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	rec := httptest.NewRecorder()
	s.TailnetHandler(p.via.Name, p.refuse).ServeHTTP(rec, req)

	var got struct {
		Flash string `json:"flash"`
	}
	if err = json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusForbidden || got.Flash != want.Error() {
		return fmt.Errorf("an unsigned action answered %d %q, want 403 %q", rec.Code, rec.Body.String(), want.Error())
	}

	return nil
}
