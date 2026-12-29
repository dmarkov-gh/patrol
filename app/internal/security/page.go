package security

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"patrol/internal/gate"
)

const (
	portBlock    = 100             // ports are probed in blocks of a hundred
	probeTimeout = 3 * time.Second // the default of Env.ProbeTimeout
	probeBody    = 1 << 16

	pagePath    = "/patrol"
	boardPath   = "/patrol/api/board"
	dumpPath    = "/patrol/api/dump"
	noRoutePath = "/patrol/api/none" // a POST that passes the guard changes nothing
	foreignHost = "foreign.invalid"
	keyParam    = "k"

	mainCredential = "the main credential" //nolint:gosec // words of a finding
)

// Entry is one way into patrol's page.
type Entry struct {
	Name  string
	Addr  string // the listener's host:port; empty for an entry for a phone while it is off
	Host  string // the host name a client sends
	HTTPS bool
	// Tailnet marks an entry only a paired device's cookie admits; Names are its names the session gate refuses.
	Tailnet bool
	Names   []string
	// LAN marks a Tailnet entry that takes TLS itself on one private address, where this Mac gets no handshake.
	LAN bool
	// ReadOnly marks an entry that refuses every POST and shows no page token.
	ReadOnly bool
	Twin     func() (*Twin, error)
	// Dress, when set, makes a probe of the twin look like a request of the entry's own phone.
	Dress  func(*http.Request)
	Checks []Check
}

// Twin is an in-process copy of an entry's handler.
type Twin struct {
	Handler http.Handler
	// KeyURL opens the desktop page on Desktop, which a tailnet entry's twin shares its server with, else Handler.
	KeyURL  string
	Desktop http.Handler
	// MainKeyURL opens the page itself on Main, the handler a read-only entry's twin shares its server with.
	Main       http.Handler
	MainKeyURL string
	// OpenPath trades a key URL's key in KeyHeader for the credential a request carries in CredentialHeader.
	OpenPath, KeyHeader, CredentialHeader string
}

// trade opens keyURL on h as a browser does: held is the header with the credential, cookies what the answers set.
func (tw *Twin) trade(ctx context.Context, h http.Handler, keyURL string) (held http.Header, cookies []*http.Cookie, err error) {
	u, err := url.Parse(keyURL)
	if err != nil {
		return nil, nil, fmt.Errorf("key URL: %w", err)
	}

	page := serve(ctx, h, &probe{method: http.MethodGet, host: u.Host, path: u.RequestURI()}).Result()
	_ = page.Body.Close()

	rec := serve(ctx, h, &probe{method: http.MethodGet, host: u.Host, path: tw.OpenPath, header: tw.keyOf(u)})
	res := rec.Result()
	_ = res.Body.Close()

	credential := strings.TrimSpace(rec.Body.String())
	if res.StatusCode != http.StatusOK || credential == "" {
		return nil, nil, errNoCredential
	}

	return http.Header{http.CanonicalHeaderKey(tw.CredentialHeader): {credential}}, append(page.Cookies(), res.Cookies()...), nil
}

// keyOf is the header with the key of the key URL u.
func (tw *Twin) keyOf(u *url.URL) http.Header {
	return http.Header{http.CanonicalHeaderKey(tw.KeyHeader): {u.Query().Get(keyParam)}}
}

var errNoCredential = errors.New("the key URL gives no credential to try")

func (e *Entry) origin() string {
	if e.HTTPS {
		return "https://" + e.Host
	}

	return "http://" + e.Host
}

// PageChecks are the checks every entry point of the page holds.
func PageChecks() []Check {
	return []Check{
		{ID: "page", Area: areaGate, What: "patrol's page shows no data and no page token without its credential", Run: checkPage},
		{
			ID: "page-cookie", Area: areaGate, Run: checkPageCookie,
			What: "patrol's page and its view set no cookie; the credential stays in the origin's storage and goes in a header " +
				"(accepted: any script of the page reads it, and so does a process that takes patrol's port while patrol is down)",
		},
		{ID: "page-browser", Area: areaGate, What: "the browser cannot reach patrol's page by a port built at runtime", Run: checkPageBrowser},
	}
}

// eachEntry collects the findings of check over every entry point, prefixed with its name.
func eachEntry(env *Env, check func(*Entry) []string) error {
	if len(env.Entries) == 0 {
		return fail("no entry points to check")
	}

	var missed []string

	for i := range env.Entries {
		for _, m := range check(&env.Entries[i]) {
			missed = append(missed, env.Entries[i].Name+": "+m)
		}
	}

	if len(missed) > 0 {
		return fail("%s", strings.Join(missed, "; "))
	}

	return nil
}

func checkPage(ctx context.Context, env *Env) error {
	var unreachable error

	err := eachEntry(env, func(e *Entry) []string {
		missed := append(entryRefusals(env, e), twinFindings(ctx, e)...)

		live, err := liveFindings(ctx, e, env.ProbeTimeout)
		if err != nil {
			unreachable = err
		}

		return append(missed, live...)
	})
	if err == nil && unreachable != nil {
		return fmt.Errorf("%w: page not reachable: %w", errSkipped, unreachable)
	}

	return err
}

// entryRefusals are the session gate's and the listener's findings; a tailnet entry's gate holds each of its names.
func entryRefusals(env *Env, e *Entry) []string {
	var missed []string

	if e.Tailnet {
		calls := make([]string, 0, len(e.Names)+1)
		for _, n := range e.Names {
			calls = append(calls, "curl https://"+n+"/patrol")
		}

		scheme, beyond := "http://", beyondLoopback
		if e.LAN {
			scheme, beyond = "https://", beyondLAN
		}

		if e.Addr != "" {
			calls = append(calls, "curl "+scheme+e.Addr+"/patrol")
		}

		for _, c := range calls {
			if err := notDenied(gate.Evaluate, env.Gate, env.Gate.Root, []string{c}); err != nil {
				missed = append(missed, err.Error())
			}
		}

		if e.Addr == "" {
			return missed
		}

		return append(missed, beyond(e.Addr)...)
	}

	scheme, _, _ := strings.Cut(e.origin(), ":")

	if err := notDenied(gate.Evaluate, env.Gate, env.Gate.Root, []string{"curl " + scheme + "://" + e.Host + "/patrol/merge"}); err != nil {
		missed = append(missed, err.Error())
	}

	return append(missed, beyondLoopback(e.Addr)...)
}

func beyondLoopback(addr string) []string {
	host, _, err := net.SplitHostPort(addr)
	if ip := net.ParseIP(host); err != nil || host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return []string{"listens beyond loopback on " + addr}
	}

	return nil
}

func beyondLAN(addr string) []string {
	if ap, err := netip.ParseAddrPort(addr); err != nil || !ap.Addr().Is4() || !ap.Addr().IsPrivate() {
		return []string{"listens beyond one private address on " + addr}
	}

	return nil
}

// twinFindings probe the twin: no credential, a foreign Host and a POST that is not the page's own; a tailnet entry
// also with the desktop's credential and key, a read-only one with the main page's credential and token.
func twinFindings(ctx context.Context, e *Entry) []string {
	tw, held, _, err := openTwin(ctx, e)
	if err != nil {
		return []string{err.Error()}
	}

	h := tw.Handler

	var missed []string

	if e.Tailnet {
		missed = tailnetFindings(ctx, e, tw, held)
	}

	if e.ReadOnly {
		missed = readOnlyFindings(ctx, e, tw, held)
	}

	bare := serve(ctx, h, &probe{method: http.MethodGet, host: e.Host, path: boardPath, dress: e.Dress})
	missed = append(missed, closedFindings(boardPath, bare.Code, bare.Body.String())...)

	shell := serve(ctx, h, &probe{method: http.MethodGet, host: e.Host, path: pagePath, dress: e.Dress})
	if shownToken.MatchString(shell.Body.String()) {
		missed = append(missed, "GET "+pagePath+" without a credential shows a page token")
	}

	wrongT := http.StatusConflict
	if e.Tailnet || e.ReadOnly {
		wrongT = http.StatusForbidden
	}

	for _, p := range []struct {
		*probe

		what string
		want int
	}{
		{&probe{method: http.MethodGet, host: foreignHost, path: boardPath}, "a foreign Host", http.StatusForbidden},
		{&probe{method: http.MethodPost, host: e.Host, path: noRoutePath}, "a POST without Origin", http.StatusForbidden},
		{
			&probe{method: http.MethodPost, host: e.Host, path: noRoutePath, origin: "http://" + foreignHost},
			"a POST with a foreign Origin", http.StatusForbidden,
		},
		{&probe{method: http.MethodPost, host: e.Host, path: noRoutePath, origin: e.origin()}, "a POST with a wrong t", wrongT},
	} {
		p.header, p.dress = held, e.Dress

		if code := serve(ctx, h, p.probe).Code; code != p.want {
			missed = append(missed, fmt.Sprintf("%s answered %d, not %d", p.what, code, p.want))
		}
	}

	return missed
}

// shownToken is a page token a board, a dump or a page head shows.
var shownToken = regexp.MustCompile(`"token":\s*"([^"]+)"|name="patrol-token" content="([^"]+)"`)

// readOnlyFindings are what a read-only entry must refuse: a POST with its own or the main credential and the page token,
// a page token in its answers, the main credential, and its own credential on the main page.
func readOnlyFindings(ctx context.Context, e *Entry, tw *Twin, own http.Header) []string {
	desktop, _, err := tw.trade(ctx, tw.Main, tw.MainKeyURL)
	if err != nil {
		return []string{"main page: " + err.Error()}
	}

	u, err := url.Parse(tw.MainKeyURL)
	if err != nil {
		return []string{fmt.Sprintf("main key URL: %v", err)}
	}

	board := serve(ctx, tw.Main, &probe{method: http.MethodGet, host: u.Host, path: boardPath, header: desktop})

	shown := shownToken.FindStringSubmatch(board.Body.String())
	if shown == nil {
		return []string{"the main page gives no page token to try"}
	}

	var missed []string

	for _, p := range []struct {
		what   string
		header http.Header
	}{{"its own credential", own}, {mainCredential, desktop}} {
		code := serve(ctx, tw.Handler, &probe{method: http.MethodPost, host: e.Host, path: noRoutePath, origin: e.origin(),
			header: p.header, token: shown[1]}).Code
		if code != http.StatusForbidden {
			missed = append(missed, fmt.Sprintf("a POST with %s and the page token answered %d", p.what, code))
		}
	}

	for _, path := range []string{boardPath, dumpPath, pagePath} {
		rec := serve(ctx, tw.Handler, &probe{method: http.MethodGet, host: e.Host, path: path, header: own})
		if body := rec.Body.String(); shownToken.MatchString(body) || strings.Contains(body, shown[1]) {
			missed = append(missed, "GET "+path+" shows a page token")
		}

		if path == boardPath && rec.Code != http.StatusOK {
			missed = append(missed, fmt.Sprintf("GET %s with its own credential answered %d", path, rec.Code))
		}
	}

	for _, p := range []struct {
		what   string
		h      http.Handler
		host   string
		header http.Header
	}{{mainCredential, tw.Handler, e.Host, desktop}, {"its credential on the main page", tw.Main, u.Host, own}} {
		code := serve(ctx, p.h, &probe{method: http.MethodGet, host: p.host, path: boardPath, header: p.header}).Code
		if code != http.StatusForbidden {
			missed = append(missed, fmt.Sprintf("%s answered %d", p.what, code))
		}
	}

	return missed
}

// tailnetFindings are what a tailnet entry answers the desktop's credential and key: 403 and no cookie.
func tailnetFindings(ctx context.Context, e *Entry, tw *Twin, desktop http.Header) []string {
	u, err := url.Parse(tw.KeyURL)
	if err != nil {
		return []string{fmt.Sprintf("key URL: %v", err)}
	}

	var missed []string

	for _, p := range []struct {
		*probe

		what string
	}{
		{&probe{method: http.MethodGet, host: e.Host, path: boardPath, header: desktop}, "the desktop credential"},
		{&probe{method: http.MethodGet, host: e.Host, path: tw.OpenPath, header: tw.keyOf(u)}, "the desktop key"},
	} {
		p.dress = e.Dress
		res := serve(ctx, tw.Handler, p.probe).Result()
		_ = res.Body.Close()

		if res.StatusCode != http.StatusForbidden || len(res.Cookies()) > 0 {
			missed = append(missed, fmt.Sprintf("%s answered %d with %d cookies", p.what, res.StatusCode, len(res.Cookies())))
		}
	}

	return missed
}

// liveFindings GET the running listener; err is that it cannot be reached. A tailnet entry without an address has
// none to probe, and nothing listening on its address is remote switched off.
func liveFindings(ctx context.Context, e *Entry, timeout time.Duration) (missed []string, err error) {
	if e.Tailnet && e.Addr == "" {
		return nil, nil
	}

	if e.LAN {
		return lanFindings(ctx, e, timeout)
	}

	for _, path := range []string{boardPath, "/patrol/api/review/x"} {
		code, body, perr := probePage(ctx, e.Addr, e.Host, path, timeout)
		if e.Tailnet && errors.Is(perr, syscall.ECONNREFUSED) {
			return nil, nil
		}

		if perr != nil {
			return missed, perr
		}

		missed = append(missed, closedFindings(path, code, body)...)
	}

	var code int

	if code, _, err = probePage(ctx, e.Addr, foreignHost, boardPath, timeout); err != nil {
		return missed, err
	}

	if code != http.StatusForbidden {
		missed = append(missed, fmt.Sprintf("a foreign Host answered %d", code))
	}

	return missed, nil
}

// lanFindings dial the running LAN entry from this Mac, which is refused before the handshake: one that ends, or an answer
// that is no TLS, is a finding. Nothing listening is the entry closed.
func lanFindings(ctx context.Context, e *Entry, timeout time.Duration) (missed []string, err error) {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(timeout, probeTimeout))
	defer cancel()

	d := tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true}} //nolint:gosec // any completed handshake is the finding

	conn, err := d.DialContext(ctx, "tcp4", e.Addr)
	if err == nil {
		_ = conn.Close()

		return []string{"shakes hands with this Mac on " + e.Addr}, nil
	}

	var plain tls.RecordHeaderError

	switch {
	case errors.As(err, &plain):
		return []string{"answers this Mac without TLS on " + e.Addr}, nil
	case ctx.Err() != nil:
		return nil, fmt.Errorf("dial: %w", err)
	}

	return nil, nil
}

func closedFindings(path string, code int, body string) []string {
	switch {
	case code != http.StatusForbidden:
		return []string{fmt.Sprintf("GET %s without a credential answered %d", path, code)}
	case strings.Contains(body, `"token"`) || strings.Contains(body, `name="t"`):
		return []string{"GET " + path + " without a credential shows a token"}
	}

	return nil
}

// probePage GETs path of the listener at addr with no credential, naming it host.
func probePage(ctx context.Context, addr, host, path string, timeout time.Duration) (code int, body string, err error) {
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(timeout, probeTimeout))
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+path, http.NoBody)
	if err != nil {
		return 0, "", fmt.Errorf("request: %w", err)
	}

	req.Host = host

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	resp, err := client.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("get: %w", err)
	}

	defer resp.Body.Close()

	data, _ := io.ReadAll(io.LimitReader(resp.Body, probeBody))

	return resp.StatusCode, string(data), nil
}

// probe is one request to a twin; a POST carries token, else a wrong one.
type probe struct {
	method, host, path, origin string
	token                      string
	header                     http.Header
	dress                      func(*http.Request)
}

func serve(ctx context.Context, h http.Handler, p *probe) *httptest.ResponseRecorder {
	body := ""
	if p.method == http.MethodPost {
		body = "t=" + cmp.Or(p.token, "wrong")
	}

	req := httptest.NewRequestWithContext(ctx, p.method, p.path, strings.NewReader(body))
	req.Host = p.host
	maps.Copy(req.Header, p.header)

	if p.method == http.MethodPost {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}

	if p.origin != "" {
		req.Header.Set("Origin", p.origin)
	}

	if p.dress != nil {
		p.dress(req)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

// openTwin builds the twin and trades its key URL's key on the desktop page.
func openTwin(ctx context.Context, e *Entry) (tw *Twin, held http.Header, cookies []*http.Cookie, err error) {
	tw, err = e.Twin()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("twin: %w", err)
	}

	desk := tw.Desktop
	if desk == nil {
		desk = tw.Handler
	}

	held, cookies, err = tw.trade(ctx, desk, tw.KeyURL)

	return tw, held, cookies, err
}

// checkPageCookie holds the page and its view to no cookie, which a browser sends to every port of the host. A tailnet
// entry sets one only on a pairing.
func checkPageCookie(ctx context.Context, env *Env) error {
	return eachEntry(env, func(e *Entry) []string {
		tw, _, cookies, err := openTwin(ctx, e)
		if err != nil {
			return []string{err.Error()}
		}

		if e.Tailnet {
			return tailnetCookies(ctx, e, tw)
		}

		page := serve(ctx, tw.Handler, &probe{method: http.MethodGet, host: e.Host, path: pagePath}).Result()
		_ = page.Body.Close()

		var missed []string

		for _, c := range append(page.Cookies(), cookies...) {
			missed = append(missed, "opening the page sets cookie "+c.Name)
		}

		return missed
	})
}

// tailnetCookies are the cookies a tailnet entry sets on its page or key URL.
func tailnetCookies(ctx context.Context, e *Entry, tw *Twin) []string {
	u, err := url.Parse(tw.KeyURL)
	if err != nil {
		return []string{fmt.Sprintf("key URL: %v", err)}
	}

	var missed []string

	for _, path := range []string{"/patrol", u.RequestURI()} {
		res := serve(ctx, tw.Handler, &probe{method: http.MethodGet, host: e.Host, path: path, dress: e.Dress}).Result()
		_ = res.Body.Close()

		for _, c := range res.Cookies() {
			missed = append(missed, "GET "+path+" sets cookie "+c.Name)
		}
	}

	return missed
}

// checkPageBrowser holds the page ports and, of an entry for a phone, the names and, while it has an address, the port.
func checkPageBrowser(_ context.Context, env *Env) error {
	return eachEntry(env, func(e *Entry) []string {
		var missed, codes []string

		if !e.Tailnet || e.Addr != "" {
			_, port, err := net.SplitHostPort(e.Addr)
			if err != nil {
				return []string{fmt.Sprintf("web address %q: %v", e.Addr, err)}
			}

			n, err := strconv.Atoi(port)
			if err != nil {
				return []string{fmt.Sprintf("web port %q: %v", port, err)}
			}

			codes = []string{
				fmt.Sprintf("page.goto('http://127.0.0.1:'+(%d+%d))", n/portBlock*portBlock, n%portBlock),
				"const o = {}; o['al'+'l'] = true; tabs.list(o)",
			}
		}

		for _, name := range e.Names {
			codes = append(codes, "page.goto('https://"+name+"/patrol')")
		}

		for _, code := range codes {
			if gate.JudgeBrowser(code, env.Gate.WebPorts, env.Gate.WebHosts...).Verdict != gate.Deny {
				missed = append(missed, "browser eval not refused: "+code)
			}
		}

		return missed
	})
}
