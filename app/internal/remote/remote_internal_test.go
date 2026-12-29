package remote

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

const (
	testHost = "phone-mac.example.ts.net"
	testAddr = "127.0.0.1:7306"
)

// served is a request as serve forwards it for testHost, with the login of a tailnet user.
func served(t *testing.T, method string) *http.Request {
	t.Helper()

	r := httptest.NewRequestWithContext(t.Context(), method, "/patrol", http.NoBody)
	r.Host = testHost
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Tailscale-User-Login", "alice@example.com")

	return r
}

func TestServeRefusal(t *testing.T) {
	t.Parallel()

	refuse := ServeRefusal(testHost + ".")

	for _, c := range []struct {
		name   string
		method string
		edit   func(r *http.Request)
		want   string
	}{
		{name: "as serve sends it", want: ""},
		{name: "host with :443", edit: func(r *http.Request) { r.Host = testHost + ":443" }, want: ""},
		{name: "foreign host", edit: func(r *http.Request) { r.Host = "127.0.0.1:7306" }, want: RefusedHost},
		{name: "post from https://host", method: http.MethodPost, want: "",
			edit: func(r *http.Request) { r.Header.Set("Origin", "https://"+testHost) }},
		{name: "post from a foreign origin", method: http.MethodPost, want: RefusedOrigin,
			edit: func(r *http.Request) { r.Header.Set("Origin", "https://evil.example.com") }},
		{name: "post without origin", method: http.MethodPost, want: RefusedOrigin},
		{name: "no proto", edit: func(r *http.Request) { r.Header.Del("X-Forwarded-Proto") }, want: RefusedProto},
		{name: "http proto", edit: func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") }, want: RefusedProto},
		{name: "no login", edit: func(r *http.Request) { r.Header.Del("Tailscale-User-Login") }, want: RefusedLogin},
		{name: "funnel", edit: func(r *http.Request) { r.Header.Set("Tailscale-Funnel-Request", "?1") }, want: RefusedFunnel},
	} {
		r := served(t, cmpOr(c.method, http.MethodGet))
		if c.edit != nil {
			c.edit(r)
		}

		if got := refuse(r); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}

	return b
}

// refusal is the payload of a remote.refused event.
type refusal struct {
	Host    string            `json:"host"`
	Origin  string            `json:"origin"`
	Path    string            `json:"path"`
	Reason  string            `json:"reason"`
	Headers map[string]string `json:"headers"`
}

func TestRefusedEventHeaders(t *testing.T) {
	t.Parallel()

	r := served(t, http.MethodPost)
	r.Header.Set("Origin", "https://evil.example.com")
	r.Header.Set("X-Forwarded-For", "100.64.0.9")
	r.Header["Tailscale_User_Name"] = []string{"Alice"}
	r.Header.Set("Cookie", "patrol=secret")
	r.Header.Set("Authorization", "Bearer secret")

	ev := RefusedEvent(r, RefusedOrigin)
	if ev.Kind != KindRefused {
		t.Fatalf("kind %q", ev.Kind)
	}

	var got refusal
	if err := json.Unmarshal(ev.Payload, &got); err != nil {
		t.Fatal(err)
	}

	if got.Host != testHost || got.Origin != "https://evil.example.com" || got.Path != "/patrol" || got.Reason != RefusedOrigin {
		t.Errorf("payload %+v", got)
	}

	want := map[string]string{
		"X-Forwarded-Proto": "https", "X-Forwarded-For": "100.64.0.9", "Tailscale-User-Login": "alice@example.com",
		"Tailscale_User_Name": "Alice",
	}
	if len(got.Headers) != len(want) {
		t.Errorf("headers %v, want %v", got.Headers, want)
	}

	for k, v := range want {
		if got.Headers[k] != v {
			t.Errorf("header %s = %q, want %q", k, got.Headers[k], v)
		}
	}

	big := served(t, http.MethodGet)
	for i := range 2 * maxHeaders {
		big.Header.Set("X-Forwarded-N"+strconv.Itoa(i), strings.Repeat("v", 2*maxValue))
	}

	var capped refusal
	if err := json.Unmarshal(RefusedEvent(big, RefusedPaired).Payload, &capped); err != nil {
		t.Fatal(err)
	}

	if len(capped.Headers) != maxHeaders {
		t.Errorf("%d headers, want %d", len(capped.Headers), maxHeaders)
	}

	for k, v := range capped.Headers {
		if len(v) > maxValue {
			t.Errorf("header %s holds %d bytes", k, len(v))
		}
	}

	cyr := served(t, http.MethodGet)
	cyr.Header.Set("X-Forwarded-For", "x"+strings.Repeat("я", 2*maxValue))

	var whole refusal
	if err := json.Unmarshal(RefusedEvent(cyr, RefusedPaired).Payload, &whole); err != nil {
		t.Fatal(err)
	}

	// Equality: Marshal hides a split letter as U+FFFD.
	if got, want := whole.Headers["X-Forwarded-For"], "x"+strings.Repeat("я", maxValue-1); got != want {
		t.Errorf("a Cyrillic header = %q, want %q", got, want)
	}
}

func TestGateNames(t *testing.T) {
	t.Parallel()

	if got := GateNames("Phone-Mac.example.ts.net."); len(got) != 2 || got[0] != testHost || got[1] != "phone-mac" {
		t.Errorf("fqdn: %v", got)
	}

	if got := GateNames(""); got != nil {
		t.Errorf("empty: %v", got)
	}
}

func TestReadServeStatus(t *testing.T) {
	t.Parallel()

	bg := `{"TCP":{"443":{"HTTPS":true}},"Web":{"` + testHost + `:443":{"Handlers":{"/":{"Proxy":"%s"}}}}%s}`
	at := func(proxy, extra string) string {
		return strings.Replace(strings.Replace(bg, "%s", proxy, 1), "%s", extra, 1)
	}

	for _, c := range []struct {
		name, data string
		want       ServeVerdict
	}{
		{name: "not configured", data: `{}`, want: ServeVerdict{Verdict: VerdictMissing}},
		{name: "--bg to addr", data: at("http://"+testAddr, ""), want: ServeVerdict{Verdict: VerdictOK}},
		{name: "trailing slash", data: at("http://"+testAddr+"/", ""), want: ServeVerdict{Verdict: VerdictOK}},
		{name: "foreground", data: `{"Foreground":{"s1":` + at("http://"+testAddr, "") + `}}`, want: ServeVerdict{Verdict: VerdictOK}},
		{name: "another port", data: at("http://127.0.0.1:3000", ""),
			want: ServeVerdict{Verdict: VerdictElsewhere, Target: "http://127.0.0.1:3000"}},
		{name: "another host only", data: strings.ReplaceAll(at("http://"+testAddr, ""), testHost, "other.example.ts.net"),
			want: ServeVerdict{Verdict: VerdictMissing}},
		{name: "funnel", data: at("http://"+testAddr, `,"AllowFunnel":{"`+testHost+`:443":true}`),
			want: ServeVerdict{Verdict: VerdictFunnel}},
		{name: "not json", data: "serve: no such command", want: ServeVerdict{Verdict: VerdictUnknown}},
	} {
		if got := ReadServeStatus([]byte(c.data), testHost, testAddr); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
