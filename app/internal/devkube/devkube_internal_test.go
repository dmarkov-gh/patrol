package devkube

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"patrol/internal/proc"
)

var errBoom = errors.New("boom")

func TestResolve(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	wt, other := filepath.Join(dir, "wt"), filepath.Join(dir, "other")

	for _, p := range []string{wt, other} {
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	link := filepath.Join(dir, "link")
	if err := os.Symlink(wt, link); err != nil {
		t.Fatal(err)
	}

	known := []string{wt}

	for _, w := range []string{other, dir + "/x/../wt", filepath.Join(dir, "gone"), "wt"} {
		if _, err := Resolve(w, known); !errors.Is(err, ErrArg) {
			t.Errorf("%s: err %v", w, err)
		}
	}

	if _, err := Resolve(link, known); err != nil {
		t.Errorf("symlink to a known worktree: %v", err)
	}
}

func TestMake(t *testing.T) {
	t.Parallel()

	var asked []string

	read := func(name string) (string, error) {
		asked = append(asked, name)

		return "--set x.y=true --set z=1 --set p=$$HOME", nil
	}

	got, err := dc.Make("up", "/w", "", []string{"--tools", "--set", "a.b=c", "--set", "d=e,f"}, read)
	want := []string{"make", "-C", "/w", "-f", "Makefile", "devkube-up", "DEVKUBE_VALUES=devenv/values.demo.yaml",
		"DEVKUBE_UP_ARGS=--set x.y=true --set z=1 --set p=$$$$HOME --set a.b=c --set d=e,f"}

	checkArgv(t, "up", got, err, want)

	if !slices.Equal(asked, []string{"DEVKUBE_UP_ARGS"}) {
		t.Errorf("up: asked %v", asked)
	}

	got, err = dc.Make("deploy", "/w", "", []string{"--set", "k=v"}, read)
	if err != nil || got[len(got)-1] != "DEVKUBE_DEPLOY_ARGS=--set x.y=true --set z=1 --set p=$$$$HOME --set k=v" {
		t.Errorf("deploy: %v %v", got, err)
	}

	asked = nil

	got, err = dc.Make("deploy", "/w", "", []string{"--host-path"}, read)
	checkArgv(t, "host-path", got, err, []string{"make", "-C", "/w", "-f", "Makefile", "devkube-deploy", "DEVKUBE_HOST_PATH=true"})

	if asked != nil {
		t.Errorf("host-path: asked %v", asked)
	}

	cases := []struct {
		verb string
		args []string
	}{
		{"up", []string{"--host-path"}}, {"down", []string{"--host-path"}},
		{"up", []string{"--set", "k=v w"}}, {"up", []string{"--set", "k"}}, {"up", []string{"--set", "k=$(x)"}},
		{"up", []string{"--set", "k=v;x"}}, {"up", []string{"--set", "1k=v"}}, {"up", []string{"--set", "-k=v"}},
		{"up", []string{"--set"}}, {"up", []string{"--other"}},
	}
	for _, c := range cases {
		if _, err := dc.Make(c.verb, "/w", "", c.args, read); !errors.Is(err, ErrArg) {
			t.Errorf("%s %v accepted", c.verb, c.args)
		}
	}

	if _, err := dc.Make("down", "/w", "", []string{"--set", "k=v"}, read); err == nil {
		t.Error("down takes no --set")
	}

	if _, err := dc.Make("up", "/w", "", []string{"--set", "k=v"}, func(string) (string, error) { return "", errBoom }); err == nil {
		t.Error("read error swallowed")
	}
}

func TestMakeFull(t *testing.T) {
	t.Parallel()

	c := &Config{Makefile: dc.Makefile, Ports: dc.Ports, Values: dc.Values, Full: "devenv/full.yaml"}
	read := func(string) (string, error) { return "", nil }

	for _, verb := range []string{"up", "deploy", "down"} {
		got, err := c.Make(verb, "/w", "", []string{"--full"}, read)
		if err != nil || got[len(got)-1] != "DEVKUBE_VALUES=devenv/full.yaml" {
			t.Errorf("%s --full: %v %v", verb, got, err)
		}
	}

	if _, err := dc.Make("up", "/w", "", []string{"--full"}, read); !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), "kind.devkube.full") {
		t.Errorf("--full with empty Full: %v", err)
	}

	if _, err := c.Make("up", "/w", "", []string{"--tools", "--full"}, read); !errors.Is(err, ErrArg) {
		t.Errorf("--tools with --full: %v", err)
	}

	if _, err := DefaultConfig().Make("up", "/w", "", []string{"--tools"}, read); !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), "kind.devkube.values") {
		t.Errorf("--tools with empty Values: %v", err)
	}
}

func varsConfig() *Config {
	return &Config{
		Makefile: dc.Makefile, Ports: dc.Ports, Values: dc.Values,
		Vars: map[string][]string{"svc/core": {"APP_ENV_FILE=.env.demo.local.ctmpl", "X_Y=1"}, "svc/other": {"A=b"}},
	}
}

func TestMakeVars(t *testing.T) {
	t.Parallel()

	c, read := varsConfig(), func(string) (string, error) { return "", nil }

	got, err := c.Make("deploy", "/w", "svc/core", []string{"--tools", "--vars"}, read)
	checkArgv(t, "vars", got, err, []string{"make", "-C", "/w", "-f", "Makefile", "devkube-deploy",
		"DEVKUBE_VALUES=devenv/values.demo.yaml", "APP_ENV_FILE=.env.demo.local.ctmpl", "X_Y=1"})

	got, err = c.Make("deploy", "/w", "svc/core", nil, read)
	checkArgv(t, "no --vars", got, err, []string{"make", "-C", "/w", "-f", "Makefile", "devkube-deploy"})
}

func TestMakeVarsRefused(t *testing.T) {
	t.Parallel()

	c, read := varsConfig(), func(string) (string, error) { return "", nil }

	for _, verb := range []string{"up", "down"} {
		if _, err := c.Make(verb, "/w", "svc/core", []string{"--vars"}, read); !errors.Is(err, ErrArg) {
			t.Errorf("%s --vars: %v", verb, err)
		}
	}

	for _, repo := range []string{"svc/none", ""} {
		_, err := c.Make("deploy", "/w", repo, []string{"--vars"}, read)
		if !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), "kind.devkube.vars") {
			t.Errorf("repo %q: %v", repo, err)
		}
	}
}

func TestValidateVars(t *testing.T) {
	t.Parallel()

	if err := varsConfig().Validate(); err != nil {
		t.Fatalf("good vars: %v", err)
	}

	cases := map[string]map[string][]string{
		"lowercase name":  {"svc/core": {"app=1"}},
		"no equals":       {"svc/core": {"APP"}},
		"unsafe value":    {"svc/core": {"APP=$(x)"}},
		"spaced value":    {"svc/core": {"APP=a b"}},
		"option value":    {"svc/core": {"APP=-x"}},
		"reserved name":   {"svc/core": {"DEVKUBE_NAMESPACE=x"}},
		"reserved helm":   {"svc/core": {"DEVKUBE_VALUES=x"}},
		"absolute repo":   {"/svc/core": {"A=b"}},
		"parent repo key": {"../core": {"A=b"}},
	}

	for name, vars := range cases {
		c := &Config{Makefile: dc.Makefile, Ports: dc.Ports, Values: dc.Values, Vars: vars}
		if err := c.Validate(); !errors.Is(err, ErrArg) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
}

func TestMakefileNames(t *testing.T) {
	t.Parallel()

	c := *dc
	c.Makefile = Makefile{
		Up: "env-up", Deploy: "env-deploy", Down: "env-down", Namespace: "NS", Service: "SVC",
		Values: "VALUES", HostPath: "MOUNT", UpArgs: "UP", DeployArgs: "SHIP",
	}

	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	got, err := c.Make("deploy", "/w", "", []string{"--tools", "--host-path", "--set", "a=b"}, func(string) (string, error) { return "", nil })
	checkArgv(t, "own names", got, err, []string{"make", "-C", "/w", "-f", "Makefile", "env-deploy", "VALUES=" + c.Values, "MOUNT=true", "SHIP=--set a=b"})

	for name, edit := range map[string]func(*Config){
		"no target":         func(c *Config) { c.Makefile.Down = "" },
		"option target":     func(c *Config) { c.Makefile.Up = "-j" },
		"lowercase var":     func(c *Config) { c.Makefile.Namespace = "ns" },
		"make's own var":    func(c *Config) { c.Makefile.Values = "MAKEFLAGS" },
		"set by patrol":     func(c *Config) { c.Vars = map[string][]string{"svc/core": {"MOUNT=x"}} },
		"option retry_wait": func(c *Config) { c.RetryWait = "-x" },
	} {
		bad := c
		edit(&bad)

		if err := bad.Validate(); !errors.Is(err, ErrArg) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}
}

func TestConfigValidateFull(t *testing.T) {
	t.Parallel()

	if err := (&Config{Makefile: dc.Makefile, Ports: dc.Ports}).Validate(); err != nil {
		t.Errorf("empty values: %v", err)
	}

	for _, full := range []string{"", "devenv/values.yaml"} {
		if err := (&Config{Makefile: dc.Makefile, Ports: dc.Ports, Values: dc.Values, Full: full}).Validate(); err != nil {
			t.Errorf("full %q: %v", full, err)
		}
	}

	for _, full := range []string{"/etc/values.yaml", "../values.yaml"} {
		if err := (&Config{Makefile: dc.Makefile, Ports: dc.Ports, Values: dc.Values, Full: full}).Validate(); !errors.Is(err, ErrArg) {
			t.Errorf("full %q accepted: %v", full, err)
		}
	}
}

func TestWithHeld(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		verb        string
		args        []string
		tools, full bool
		sets        []string
		want        []string
	}{
		{"deploy tools", "deploy", []string{"--set", "a=b"}, true, false, nil, []string{"--set", "a=b", "--tools"}},
		{"deploy tools no args", "deploy", nil, true, false, nil, []string{"--tools"}},
		{"deploy full", "deploy", []string{"--host-path"}, false, true, nil, []string{"--host-path", "--full"}},
		{"tools flag present", "deploy", []string{"--tools", "--host-path"}, true, false, nil, []string{"--tools", "--host-path"}},
		{"full flag present", "deploy", []string{"--full"}, true, false, nil, []string{"--full"}},
		{"other flag present", "deploy", []string{"--tools"}, false, true, nil, []string{"--tools"}},
		{"not held", "deploy", []string{"--host-path"}, false, false, nil, []string{"--host-path"}},
		{"up", "up", []string{"--set", "a=b"}, true, false, []string{"c=d"}, []string{"--set", "a=b"}},
		{"down", "down", nil, false, true, []string{"c=d"}, nil},
		{"deploy set from up", "deploy", nil, false, false, []string{"demo.enabled=true"},
			[]string{"--set", "demo.enabled=true"}},
		{"explicit set comes last", "deploy", []string{"--set", "a=2"}, false, false, []string{"a=1"},
			[]string{"--set", "a=1", "--set", "a=2"}},
		{"other key stays", "deploy", []string{"--set", "a=2"}, false, false, []string{"a=1", "b=1"},
			[]string{"--set", "a=1", "--set", "b=1", "--set", "a=2"}},
		{"comma operands", "deploy", []string{"--set", "b=3"}, false, false, []string{"a=1,b=2"},
			[]string{"--set", "a=1,b=2", "--set", "b=3"}},
		{"sets with tools", "deploy", nil, true, false, []string{"b=1"}, []string{"--set", "b=1", "--tools"}},
	}
	for _, c := range cases {
		in := slices.Clone(c.args)

		if got := WithHeld(c.verb, c.args, c.tools, c.full, c.sets); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}

		if !slices.Equal(in, c.args) {
			t.Errorf("%s: input changed to %v", c.name, c.args)
		}
	}
}

func TestSetOperands(t *testing.T) {
	t.Parallel()

	got := SetOperands([]string{"--tools", "--set", "a=b", "--host-path", "--set", "c=d"})
	if want := []string{"a=b", "c=d"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	if got := SetOperands([]string{"--tools"}); len(got) != 0 {
		t.Errorf("got %v, want none", got)
	}
}

func checkArgv(t *testing.T, what string, got []string, err error, want []string) {
	t.Helper()

	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%s: %v %v", what, got, err)
	}
}

func TestMakeTarget(t *testing.T) {
	t.Parallel()

	got, err := MakeTarget("/w", "check-all", []string{"check-all-fix", "check-all"}, nil)
	checkArgv(t, "listed", got, err, []string{"make", "-C", "/w", "-f", "Makefile", "check-all"})

	got, err = MakeTarget("/w", "check-all", []string{"check-all"}, []string{"FILTER=Foo::bar-1,Baz.php", "X="})
	checkArgv(t, "vars", got, err, []string{"make", "-C", "/w", "-f", "Makefile", "check-all", "FILTER=Foo::bar-1,Baz.php", "X="})

	for _, v := range []string{"x;id", "$(id)", "`id`", "a b", "'x'", `"x"`, "a|b", "a>b", "-f", "a&b", "a*", "a\nb"} {
		if _, err = MakeTarget("/w", "check-all", []string{"check-all"}, []string{"FILTER=" + v}); !errors.Is(err, ErrArg) {
			t.Errorf("value %q: %v", v, err)
		}
	}

	for _, c := range []struct {
		target  string
		allowed []string
	}{
		{"e2e", []string{"check-all"}},
		{"e2e", []string{"check-all", "check-all-fix"}},
		{"check-all X=1", []string{"check-all"}},
		{"-f", []string{"check-all"}},
		{"check-all", nil},
	} {
		_, err := MakeTarget("/w", c.target, c.allowed, nil)
		if !errors.Is(err, ErrArg) {
			t.Errorf("%q in %v: %v", c.target, c.allowed, err)

			continue
		}

		for _, a := range c.allowed {
			if !strings.Contains(err.Error(), a) {
				t.Errorf("%q in %v: error %q omits %q", c.target, c.allowed, err, a)
			}
		}
	}
}

func TestPrintRule(t *testing.T) {
	t.Parallel()

	if PrintRule != "devkube-print-%: ; @printf \"%s\\n\" \"$($*)\"\n" || PrintTarget("V") != "devkube-print-V" {
		t.Errorf("print rule changed: %q", PrintRule)
	}
}

var dc = func() *Config {
	c := DefaultConfig()
	c.Values = "devenv/values.demo.yaml"

	return c
}()

func TestPortAndGrpc(t *testing.T) {
	t.Parallel()

	for _, p := range []string{"80", "18079", "18100", "x", ""} {
		if _, err := dc.Port(p); !errors.Is(err, ErrArg) {
			t.Errorf("port %q accepted", p)
		}
	}

	got, err := dc.Grpc("18082", "pkg.Service/Method", []string{"-d", `{"a":1}`})
	if err != nil || got[len(got)-1] != "http://localhost:18082/pkg.Service/Method" || !slices.Contains(got, `{"a":1}`) {
		t.Errorf("grpc: %v %v", got, err)
	}

	for _, c := range [][]string{{"-d", "@/etc/passwd"}, {"-d"}, {"-H", "x"}, {"-H", "@x"}, {"-d", "{}", "-H"}} {
		if _, err := dc.Grpc("18082", "pkg.Service/Method", c); !errors.Is(err, ErrArg) {
			t.Errorf("%v accepted", c)
		}
	}

	if _, err := dc.Grpc("18082", "../x", nil); !errors.Is(err, ErrArg) {
		t.Error("bad method accepted")
	}
}

func TestParseHTTP(t *testing.T) {
	t.Parallel()

	r, err := dc.ParseHTTP([]string{"18080", "/a?b=1", "-H", "X-Real-IP: 1.2.3.4", "-d", "{}"})
	if err != nil || r.URL != "http://localhost:18080/a?b=1" || r.Method != http.MethodPost || len(r.Headers) != 1 {
		t.Errorf("%+v %v", r, err)
	}

	for _, c := range [][]string{
		{"80", "/"}, {"18080", "x"}, {"18080", "//evil"}, {"18080", "/", "-d", "@f"}, {"18080", "/", "-T", "f"},
		{"18080", "/", "-H", "bad\r\nX: y"}, {"18080", "/", "-X", "get"},
	} {
		if _, err := dc.ParseHTTP(c); !errors.Is(err, ErrArg) {
			t.Errorf("%v accepted", c)
		}
	}
}

func TestDo(t *testing.T) {
	t.Parallel()

	const date = "Thu, 01 Jan 2026 00:00:00 GMT"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", "text/plain")
		h.Set("Date", date)
		h.Set("X-Demo", "yes")
		h.Add("Set-Cookie", "a=1")
		h.Add("Set-Cookie", "b=2")

		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	var buf bytes.Buffer

	if err := Do(t.Context(), &Request{Method: http.MethodGet, URL: srv.URL}, &buf); err != nil {
		t.Fatal(err)
	}

	want := "HTTP/1.1 200 OK\nContent-Length: 2\nContent-Type: text/plain\nDate: " + date +
		"\nSet-Cookie: a=1\nSet-Cookie: b=2\nX-Demo: yes\n\nok"
	if buf.String() != want {
		t.Errorf("got %q, want %q", buf.String(), want)
	}
}

// loginGateway fakes the login: each one issues the next numbered session; /api answers status and echoes the cookies.
type loginGateway struct {
	logins, calls, status atomic.Int32
	redirect              string
	noCSRF                bool
}

func (g *loginGateway) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Made-Up") != "yes" {
		w.WriteHeader(http.StatusTeapot)

		return
	}

	switch r.URL.Path {
	case "/in":
		g.start(w)
	case "/back":
		g.finish(w, r)
	default:
		g.api(w, r)
	}
}

func setCookie(w http.ResponseWriter, name, value string) {
	w.Header().Add("Set-Cookie", name+"="+value)
}

func (g *loginGateway) start(w http.ResponseWriter) {
	n := strconv.Itoa(int(g.logins.Add(1)))
	to := g.redirect

	if to == "" {
		to = "/back?s=state-" + n
	}

	setCookie(w, "st", "state-"+n)
	_, _ = fmt.Fprintf(w, `{"data":{"redirect":{"method":"GET","url":%q}}}`, to)
}

func (g *loginGateway) finish(w http.ResponseWriter, r *http.Request) {
	n := strings.TrimPrefix(r.URL.Query().Get("s"), "state-")

	if c, err := r.Cookie("st"); err != nil || c.Value != "state-"+n {
		w.WriteHeader(http.StatusTeapot)

		return
	}

	setCookie(w, "sess", "token-"+n)

	if !g.noCSRF {
		setCookie(w, "xs", "csrf-"+n)
	}

	w.Header().Set("Location", "/")
	w.WriteHeader(http.StatusFound)
}

func (g *loginGateway) api(w http.ResponseWriter, r *http.Request) {
	g.calls.Add(1)

	sess, err := r.Cookie("sess")
	if err != nil || r.Header.Get("X-Proof") != strings.Replace(sess.Value, "token", "csrf", 1) {
		w.WriteHeader(http.StatusTeapot)

		return
	}

	w.Header().Set("X-Echo", r.Header.Get("Cookie"))
	setCookie(w, "fresh", "fresh-value")
	setCookie(w, "gone", "")

	if code := int(g.status.Load()); code != 0 {
		w.WriteHeader(code)
	}

	body := r.Header.Get("Cookie") + " fresh-value state-" + strconv.Itoa(int(g.logins.Load())) + " done"
	_, _ = io.WriteString(w, body) //nolint:gosec // a test server
}

// startGateway serves g and returns a config whose ports hold the server's, and that port.
func startGateway(t *testing.T, g *loginGateway) (cfg *Config, port string) {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(srv.Close)

	_, port, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}

	cfg = DefaultConfig()
	cfg.Ports = Ports{First: 1, Last: 65535}
	cfg.ToolsAuth = ToolsAuth{
		Login: "/in", Headers: []string{"X-Made-Up: yes"}, CSRFCookie: "xs", CSRFHeader: "X-Proof", TTL: time.Hour,
	}

	return cfg, port
}

func toolsRequest(t *testing.T, cfg *Config, port, dir string) Request {
	t.Helper()

	s, err := cfg.ToolsSession(t.Context(), port, dir)
	if err != nil {
		t.Fatal(err)
	}

	return Request{Method: http.MethodGet, URL: "http://localhost:" + port + "/api", Headers: []string{"X-Proof: stale"}, Auth: s}
}

func TestToolsLogin(t *testing.T) {
	t.Parallel()

	g := &loginGateway{}
	cfg, port := startGateway(t, g)
	r := toolsRequest(t, cfg, port, t.TempDir())

	want := map[string]string{"st": "state-1", "sess": "token-1", "xs": "csrf-1"}
	if !maps.Equal(r.Auth.Cookies, want) {
		t.Errorf("cookies %v", r.Auth.Cookies)
	}

	var buf bytes.Buffer

	if err := Do(t.Context(), &r, &buf); err != nil || !strings.HasPrefix(buf.String(), "HTTP/1.1 200 OK\n") {
		t.Errorf("%v %q", err, buf.String())
	}

	for name, bad := range map[string]*loginGateway{
		"host":     {redirect: "http://evil.test/back?s=state-1"},
		"two /":    {redirect: "//evil.test/back?s=state-1"},
		"no csrf":  {noCSRF: true},
		"bad url":  {redirect: "/back?s=state-1\x7f"},
		"callback": {redirect: "/back?s=state-9"},
	} {
		c, p := startGateway(t, bad)

		_, err := c.ToolsSession(t.Context(), p, t.TempDir())
		if err == nil {
			t.Fatalf("%s: logged in", name)
		}

		for _, secret := range []string{"state-", "token-", "csrf-", "evil"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%s: %v holds %s", name, err, secret)
			}
		}
	}
}

func TestToolsSessionCache(t *testing.T) {
	t.Parallel()

	g := &loginGateway{}
	cfg, port := startGateway(t, g)
	dir := filepath.Join(t.TempDir(), "cache")

	first := toolsRequest(t, cfg, port, dir)
	if again := toolsRequest(t, cfg, port, dir); g.logins.Load() != 1 || !again.Auth.cached || first.Auth.cached {
		t.Fatalf("logins %d, cached %v", g.logins.Load(), again.Auth.cached)
	}

	for path, mode := range map[string]os.FileMode{dir: 0o700, first.Auth.file: 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: %v %v, want %o", path, err, info, mode)
		}
	}

	aged := *first.Auth
	aged.At = time.Now().Add(-2 * time.Hour)

	if err := aged.save(); err != nil {
		t.Fatal(err)
	}

	toolsRequest(t, cfg, port, dir)

	if g.logins.Load() != 2 {
		t.Errorf("logins after ttl %d", g.logins.Load())
	}

	for _, c := range []struct{ status, logins, calls int32 }{{http.StatusUnauthorized, 3, 2}, {http.StatusForbidden, 3, 1}} {
		r := toolsRequest(t, cfg, port, dir)
		checkResend(t, g, &r, c.status, c.logins, c.calls)
	}
}

// checkResend sends r to an API answering status and compares the logins so far and the calls r made.
func checkResend(t *testing.T, g *loginGateway, r *Request, status, logins, calls int32) {
	t.Helper()

	g.status.Store(status)
	g.calls.Store(0)

	var buf bytes.Buffer

	if err := Do(t.Context(), r, &buf); err != nil {
		t.Fatal(err)
	}

	if g.logins.Load() != logins || g.calls.Load() != calls {
		t.Errorf("%d: logins %d calls %d", status, g.logins.Load(), g.calls.Load())
	}
}

func TestDoRedactsToolsSession(t *testing.T) {
	t.Parallel()

	cfg, port := startGateway(t, &loginGateway{})
	r := toolsRequest(t, cfg, port, t.TempDir())
	r.Auth.Cookies["empty"] = ""

	var buf bytes.Buffer

	if err := Do(t.Context(), &r, &buf); err != nil {
		t.Fatal(err)
	}

	out := buf.String()

	for _, secret := range []string{"state-1", "token-1", "csrf-1", "fresh-value"} {
		if strings.Contains(out, secret) {
			t.Errorf("%s printed: %q", secret, out)
		}
	}

	for _, want := range []string{
		"Set-Cookie: <redacted>\nSet-Cookie: <redacted>\n", "X-Echo: empty=; sess=<redacted>; st=<redacted>; xs=<redacted>\n",
		" <redacted> <redacted> done",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in %q", want, out)
		}
	}
}

func TestDoManyToolsAuth(t *testing.T) {
	t.Parallel()

	g := &loginGateway{}
	cfg, port := startGateway(t, g)
	dir := t.TempDir()
	toolsRequest(t, cfg, port, dir)
	r := toolsRequest(t, cfg, port, dir)

	g.status.Store(http.StatusUnauthorized)

	var buf bytes.Buffer

	if err := DoMany(t.Context(), &r, 5, 20, &buf); err != nil {
		t.Fatal(err)
	}

	if buf.String() != "401: 20\n" || g.logins.Load() != 1 || g.calls.Load() != 20 {
		t.Errorf("%q logins %d calls %d", buf.String(), g.logins.Load(), g.calls.Load())
	}

	if _, err := os.Stat(r.Auth.file); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("cache kept: %v", err)
	}
}

// signedEcho counts in wrong the requests whose signature is not secret's over the bytes received, and echoes both.
func signedEcho(secret string, wrong *atomic.Int32) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		h := hmac.New(sha256.New, []byte(secret))
		_, _ = h.Write(body)
		got := r.Header.Values("X-Made-Sig")

		if len(got) != 1 || got[0] != hex.EncodeToString(h.Sum(nil)) {
			wrong.Add(1)
		}

		w.Header().Set("X-Echo", strings.Join(got, ""))
		_, _ = io.WriteString(w, secret+" "+strings.Join(got, "")) //nolint:gosec // a test server
	}
}

// gzipEcho keeps each request's Accept-Encoding and Range in seen and replies text, gzipped when asked for.
func gzipEcho(text string, seen chan<- string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		enc := r.Header.Get("Accept-Encoding")
		seen <- enc + "|" + r.Header.Get("Range")

		if !strings.Contains(enc, "gzip") {
			_, _ = io.WriteString(w, text)

			return
		}

		w.Header().Set("Content-Encoding", "gzip")

		z := gzip.NewWriter(w)
		_, _ = io.WriteString(z, text)
		_ = z.Close()
	}
}

func TestDoDropsEncodingAndRange(t *testing.T) {
	t.Parallel()

	sign := &Sign{Header: "X-Made-Sig", Secret: "made-up-key"}

	for name, c := range map[string]struct {
		r    Request
		text string
	}{
		"session": {Request{Auth: &ToolsSession{
			Cookies: map[string]string{"sess": "token-1"}, auth: ToolsAuth{CSRFCookie: "sess", CSRFHeader: "X-Proof"},
		}}, "token-1"},
		"sign": {Request{Sign: sign}, sign.Secret + " " + sign.mac("")},
	} {
		seen := make(chan string, 3)
		srv := httptest.NewServer(gzipEcho(c.text, seen))
		t.Cleanup(srv.Close)

		r := c.r
		r.Method, r.URL = http.MethodGet, srv.URL

		var buf bytes.Buffer

		r.Headers = []string{"accept-encoding: gzip", "Range: bytes=0-3"}
		if err := Do(t.Context(), &r, &buf); err != nil {
			t.Fatal(err)
		}

		want := "\n\n" + strings.TrimSuffix(strings.Repeat(redacted+" ", len(strings.Fields(c.text))), " ")
		if !strings.HasSuffix(buf.String(), want) {
			t.Errorf("%s: %q", name, buf.String())
		}

		r.Headers = []string{"Accept-Encoding: br", "range: bytes=0-3"}
		if err := DoMany(t.Context(), &r, 2, 2, &buf); err != nil {
			t.Fatal(err)
		}

		for range 3 {
			if got := <-seen; got != "gzip|" {
				t.Errorf("%s: the server got %q", name, got)
			}
		}
	}
}

func TestDoSigns(t *testing.T) {
	t.Parallel()

	const secret = "made-up-key"

	var wrong atomic.Int32

	srv := httptest.NewServer(signedEcho(secret, &wrong))
	defer srv.Close()

	sign := &Sign{Header: "X-Made-Sig", Secret: secret}

	for _, body := range []string{`{"name":"Ünï — ключ"}`, ""} {
		r := Request{Method: http.MethodPost, URL: srv.URL, Body: body, Headers: []string{"x-made-sig: stale"}, Sign: sign}

		var buf bytes.Buffer

		if err := Do(t.Context(), &r, &buf); err != nil {
			t.Fatal(err)
		}

		out := buf.String()
		if strings.Contains(out, secret) || strings.Contains(out, sign.mac(body)) ||
			!strings.Contains(out, "X-Echo: <redacted>\n") || !strings.HasSuffix(out, "\n\n<redacted> <redacted>") {
			t.Errorf("%q: %q", body, out)
		}

		if err := DoMany(t.Context(), &r, 3, 6, &buf); err != nil {
			t.Fatal(err)
		}
	}

	if wrong.Load() != 0 {
		t.Errorf("%d requests with a wrong signature", wrong.Load())
	}
}

func TestToolsAuthValidate(t *testing.T) {
	t.Parallel()

	c := DefaultConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	if _, err := c.ToolsSession(t.Context(), "18080", t.TempDir()); !errors.Is(err, ErrArg) ||
		!strings.Contains(err.Error(), "kind.devkube.tools_auth") {
		t.Errorf("empty section: %v", err)
	}

	good := ToolsAuth{Login: "/in", Headers: []string{"A: b"}, CSRFCookie: "c", CSRFHeader: "X-C", TTL: time.Minute}
	c.ToolsAuth = good

	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	for name, spoil := range map[string]func(*ToolsAuth){
		"relative": func(a *ToolsAuth) { a.Login = "in" },
		"host":     func(a *ToolsAuth) { a.Login = "//evil/in" },
		"header":   func(a *ToolsAuth) { a.Headers = []string{"A"} },
		"cookie":   func(a *ToolsAuth) { a.CSRFCookie = "" },
		"csrf":     func(a *ToolsAuth) { a.CSRFHeader = "" },
		"ttl":      func(a *ToolsAuth) { a.TTL = 0 },
	} {
		c.ToolsAuth = good
		spoil(&c.ToolsAuth)

		if err := c.Validate(); !errors.Is(err, ErrArg) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSignValidate(t *testing.T) {
	t.Parallel()

	c := DefaultConfig()
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Signing(); !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), "kind.devkube.sign") {
		t.Errorf("empty section: %v", err)
	}

	for _, s := range []Sign{{Header: "X-S"}, {Secret: "hidden-key"}, {Header: "hidden key", Secret: "X-S"}} {
		c.Sign = s

		if err := c.Validate(); !errors.Is(err, ErrArg) || strings.Contains(err.Error(), "hidden") {
			t.Errorf("%+v: %v", s, err)
		}
	}
}

func TestDoManyConcurrent(t *testing.T) {
	t.Parallel()

	var inflight atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := inflight.Add(1)
		defer inflight.Add(-1)

		time.Sleep(50 * time.Millisecond)

		if n > 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer srv.Close()

	var buf bytes.Buffer

	if err := DoMany(t.Context(), &Request{Method: http.MethodGet, URL: srv.URL}, 5, 10, &buf); err != nil {
		t.Fatal(err)
	}

	total := 0

	for l := range strings.SplitSeq(strings.TrimSpace(buf.String()), "\n") {
		_, n, ok := strings.Cut(l, ": ")
		c, err := strconv.Atoi(n)

		if !ok || err != nil {
			t.Fatalf("bad line %q", l)
		}

		total += c
	}

	if total != 10 || !strings.Contains(buf.String(), "200: ") || !strings.Contains(buf.String(), "503: ") {
		t.Errorf("summary %q", buf.String())
	}
}

func TestDoManyLimits(t *testing.T) {
	t.Parallel()

	r := Request{Method: http.MethodGet, URL: "http://localhost:1"}

	for _, c := range [][2]int{{0, 5}, {5, 2}, {5, 201}, {51, 100}, {-1, 5}} {
		var buf bytes.Buffer

		if err := DoMany(t.Context(), &r, c[0], c[1], &buf); !errors.Is(err, ErrArg) || buf.Len() != 0 {
			t.Errorf("parallel %d requests %d: err %v out %q", c[0], c[1], err, buf.String())
		}
	}
}

func TestCheckMake(t *testing.T) {
	t.Parallel()

	ok := "# c\n\nA_B ?= x\nC:=1\nD = \"q/r@s=t\"\nE=''\nF=\n" +
		"G=\"--set demo.workersEnabled=true\"\nH='--set a=b --set c=d'\n"
	bads := []string{
		"SHELL=/bin/sh", "MAKEFLAGS = x", "MAKEFILES=x", "MAKESHELL=x", "A=$(B)", "A=b\\", "A=`id`",
		"include x", "a=b\n\tcmd", "# c\\", "export SHELL := x", "X=a; touch f", "MAKE=x", "MAKE_X=1", "PATH=/x", "A=b c",
		"export A=b", "A=\"b'", "A=\"b\" c",
		"A=\"--set a=$(x)\"", "A=\"--set a=b; c\"", "A=\"--set a=b;\"", "A=\"--set a=b --post-renderer ./x\"", "A=\"--set a=`x`\"", "A=\"--foo a=b\"", "A=--set a=b",
		"A=\"--set a=b", "A=\"--set a=b  --set c=d\"", "A=\"--set a=b\" c", "SHELL=\"--set a=b\"", "A='b c'", "DEVKUBE_DEPLOY_ARGS=--kubeconfig=./k", "DEVKUBE_DEPLOY_ARGS=\"--post-renderer=./x\"",
	}

	dir := t.TempDir()
	if err := CheckMake(dir); err != nil {
		t.Errorf("no .env: %v", err)
	}

	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	write(ok)

	if err := CheckMake(dir); err != nil {
		t.Errorf("valid .env: %v", err)
	}

	for _, b := range bads {
		write(b)

		if err := CheckMake(dir); !errors.Is(err, ErrArg) {
			t.Errorf("%q accepted", b)
		}
	}

	if err := os.Remove(filepath.Join(dir, ".env")); err != nil {
		t.Fatal(err)
	}

	for _, n := range []string{"GNUmakefile", "makefile", "gnumakefile", "MAKEFILE", "MakeFile"} {
		d := t.TempDir()
		if err := os.WriteFile(filepath.Join(d, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}

		if err := CheckMake(d); !errors.Is(err, ErrArg) {
			t.Errorf("%s accepted", n)
		}
	}
}

func TestCheckMakeSmuggling(t *testing.T) {
	t.Parallel()

	bads := []string{
		"A=b\rSHELL=x", "A=b\r\r", "A=b\r\r\n", "A=b\rc", "A=\rb", "A=b\vc", "A=b\fc", "A=b\x00c", "A=b\x00",
		"A=b SHELL=x", "A=b\u0085SHELL=x", "A=b\\\n", "A=b\\\r\n", "A=b\\\nSHELL=x", "# c\\\r\n", "# c\\\r\r\n",
		"# c\\\nSHELL=x", "# c\\\rSHELL=x", "A=b\n\rSHELL=x", "A=\"b\nc\"", "A='b\nc'", "A=b c", "A=b\tc", "A=\"b c\"",
		"A=b\t\\\n", "A=b # c", "A=b\r\n\\\nSHELL=x",
	}

	for _, b := range bads {
		dir := t.TempDir()
		put(t, dir, ".env", b)

		if err := CheckMake(dir); !errors.Is(err, ErrArg) {
			t.Errorf("CheckMake %q accepted: %v", b, err)
		}

		for _, n := range []string{".env", ".env.ci"} {
			m := newMakeRepo(t)
			put(t, m.w, n, b)

			if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
				t.Errorf("CheckMakeRun %s %q accepted: %v", n, b, err)
			}
		}
	}
}

type makeRepo struct {
	t    *testing.T
	w, r string
}

func newMakeRepo(t *testing.T) makeRepo {
	t.Helper()

	m := makeRepo{t, t.TempDir(), t.TempDir()}
	for _, d := range []string{m.w, m.r} {
		put(t, d, "Makefile", "a:\n")
		put(t, d, "x.mk", "b:\n")
	}

	return m
}

func put(t *testing.T, dir, name, s string) {
	t.Helper()

	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckMakeRunEnv(t *testing.T) {
	t.Parallel()

	m := newMakeRepo(t)
	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); err != nil {
		t.Fatalf("clean: %v", err)
	}

	put(t, m.w, ".env", "A=rel/path\n")

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); err != nil {
		t.Errorf("relative .env: %v", err)
	}

	for _, e := range []string{
		`X="--set demo.workersEnabled=true"`,
		`X="--set a.b=true --set c=d"`,
	} {
		put(t, m.w, ".env", e+"\n")

		if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); err != nil {
			t.Errorf("%q refused: %v", e, err)
		}
	}

	for _, e := range []string{
		"A=/Users/me", "A=\"/x\"", "A=a/../b", "A=x,source=y", "A=a=b", `A="a=b"`,
		`X="--set a=x,source=y"`, `X="--set a=/abs"`, `X="--set a=../b"`, `X="--set a=b=c"`,
		`X="--set a=b --set c=/abs"`, `X="--set a,b=c"`, `X=--set a=b`,
	} {
		put(t, m.w, ".env", e+"\n")

		if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
			t.Errorf("%q accepted", e)
		}
	}
}

func TestCheckMakeEnvInheritedValue(t *testing.T) {
	const path = "/var/cache/go-build"

	hostPath := os.Getenv("PATH")

	t.Setenv("GOCACHE", path)

	for _, n := range []string{"PATH", "SHELL", "MAKEFLAGS", "GIT_DIR", "PATROL_X"} {
		t.Setenv(n, path)
	}

	m := newMakeRepo(t)

	for _, c := range []struct {
		line string
		ok   bool
	}{
		{"GOCACHE=" + path, true},
		{"GOCACHE=/var/cache/other", false},
		{`GOCACHE="` + path + `"`, false},
		{"PATH=" + path, false},
		{"SHELL=" + path, false},
		{"MAKEFLAGS=" + path, false},
		{"GIT_DIR=" + path, false},
		{"PATROL_X=" + path, false},
	} {
		put(t, m.w, ".env", c.line+"\n")

		for name, err := range map[string]error{
			"CheckMake":    CheckMake(m.w),
			"CheckMakeRun": CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil),
		} {
			if c.ok && err != nil || !c.ok && !errors.Is(err, ErrArg) {
				t.Errorf("%s %q: %v", name, c.line, err)
			}
		}
	}

	t.Setenv("PATH", hostPath)

	if err := os.Unsetenv("GOCACHE"); err != nil {
		t.Fatal(err)
	}

	def := proc.DefaultGoCaches(t.Context())["GOCACHE"]
	put(t, m.w, ".env", "GOCACHE="+def+"\n")

	if err := errors.Join(CheckMake(m.w), CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil)); def == "" || err != nil {
		t.Errorf("go default %q: %v", def, err)
	}

	put(t, m.w, ".env", "GOCACHE="+path+"\n")

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("unset GOCACHE, other path: %v", err)
	}
}

func TestCheckMakeRunEnvFiles(t *testing.T) {
	t.Parallel()

	for _, c := range []struct{ name, body string }{
		{".env.ci", "X := $(shell id)\n"},
		{".env.ci", "X=a,b\n"},
		{".env.local", "X=/abs\n"},
	} {
		m := newMakeRepo(t)
		put(t, m.w, c.name, c.body)

		if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
			t.Errorf("%s %q accepted: %v", c.name, c.body, err)
		}
	}

	m := newMakeRepo(t)
	put(t, m.w, ".env.ci", "X=ok\n")

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); err != nil {
		t.Errorf("good .env.ci: %v", err)
	}

	for _, inc := range []string{
		"include $(ENV_CI_FILE_PATH)", "include ${ENV_CI_FILE_PATH}", "-include $(ENV_CI_FILE_PATH)",
	} {
		mi := newMakeRepo(t)
		for _, d := range []string{mi.w, mi.r} {
			put(t, d, "Makefile", inc+"\n")
		}

		put(t, mi.w, ".env.ci", "ENV_CI_FILE_PATH=sub/x\n")

		if err := CheckMakeRun(t.Context(), mi.w, mi.r, nil, nil, nil); !errors.Is(err, ErrArg) {
			t.Errorf("%q with ENV_CI_FILE_PATH accepted: %v", inc, err)
		}

		put(t, mi.w, ".env.ci", "X=ok\n")

		if err := CheckMakeRun(t.Context(), mi.w, mi.r, nil, nil, nil); err != nil {
			t.Errorf("%q with X=ok: %v", inc, err)
		}
	}

	m = newMakeRepo(t)
	for _, d := range []string{m.w, m.r} {
		put(t, d, "Makefile", "include Makefile.base\n")
	}

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("include Makefile.base accepted: %v", err)
	}
}

func TestCheckMakeRunEnvSameAsCheckout(t *testing.T) {
	t.Parallel()

	m := newMakeRepo(t)
	for _, d := range []string{m.w, m.r} {
		put(t, d, ".env.example", "SESSION_PATH=/\n")
	}

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); err != nil {
		t.Errorf("identical .env.example: %v", err)
	}

	put(t, m.w, ".env.example", "SESSION_PATH=/\nOTHER=/x\n")

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("changed .env.example accepted: %v", err)
	}

	put(t, m.w, ".env.example", "SESSION_PATH=/\nA=b\n")

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("differing .env.example accepted: %v", err)
	}

	n := newMakeRepo(t)
	put(t, n.w, ".env.example", "SESSION_PATH=/\n")

	if err := CheckMakeRun(t.Context(), n.w, n.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("worktree-only .env.example accepted: %v", err)
	}

	o := newMakeRepo(t)
	put(t, o.w, ".env", "A=/x\n")

	if err := CheckMakeRun(t.Context(), o.w, o.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("worktree-only .env accepted: %v", err)
	}
}

func TestCheckMakeRunEnvSameSkipsLineRules(t *testing.T) {
	t.Parallel()

	p := newMakeRepo(t)
	for _, d := range []string{p.w, p.r} {
		put(t, d, ".env", "A=b c\n")
	}

	if err := CheckMakeRun(t.Context(), p.w, p.r, nil, nil, nil); err != nil {
		t.Errorf("identical .env refused: %v", err)
	}

	const ref = "MAIL_FROM_NAME=\"${APP_NAME}\"\n"

	q := newMakeRepo(t)
	for _, d := range []string{q.w, q.r} {
		put(t, d, ".env.example", ref)
	}

	if err := CheckMakeRun(t.Context(), q.w, q.r, nil, nil, nil); err != nil {
		t.Errorf("identical .env.example with ${VAR} refused: %v", err)
	}

	put(t, q.w, ".env.example", ref+"A=b\n")

	if err := CheckMakeRun(t.Context(), q.w, q.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("changed .env.example with ${VAR} accepted: %v", err)
	}

	u := newMakeRepo(t)
	put(t, u.w, ".env.example", ref)

	if err := CheckMakeRun(t.Context(), u.w, u.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("worktree-only .env.example with ${VAR} accepted: %v", err)
	}

	v := newMakeRepo(t)
	for _, d := range []string{v.w, v.r} {
		put(t, d, "Makefile", "include $(ENV_CI_FILE_PATH)\n")
		put(t, d, ".env.ci", "ENV_CI_FILE_PATH=sub/x\n")
	}

	if err := CheckMakeRun(t.Context(), v.w, v.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("identical .env.ci naming an include accepted: %v", err)
	}
}

func TestCheckMakeRunCtmpl(t *testing.T) {
	t.Parallel()

	m := newMakeRepo(t)
	put(t, m.w, ".env.demo.ctmpl", "{{- with $service := secret \"a/data/b\" }}\n")
	put(t, m.w, ".env.demo.local.ctmpl", "{{- with $service := secret \"a/data/b\" }}\n")

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); err != nil {
		t.Errorf(".ctmpl templates: %v", err)
	}

	put(t, m.w, ".env.local", "X=/abs\n")

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("bad .env.local beside .ctmpl accepted: %v", err)
	}

	m = newMakeRepo(t)
	for _, d := range []string{m.w, m.r} {
		put(t, d, "Makefile", "include .env.demo.ctmpl\n")
	}

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("include .env.demo.ctmpl accepted: %v", err)
	}
}

func TestCheckMakeRunLinks(t *testing.T) {
	t.Parallel()

	m := newMakeRepo(t)
	if err := os.Symlink("/etc", filepath.Join(m.w, "out")); err != nil {
		t.Fatal(err)
	}

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("link out accepted: %v", err)
	}

	for _, d := range []string{m.w, m.r} {
		if err := os.Symlink("x.mk", filepath.Join(d, "same")); err != nil && !errors.Is(err, os.ErrExist) {
			t.Fatal(err)
		}
	}

	if err := os.Remove(filepath.Join(m.w, "out")); err != nil {
		t.Fatal(err)
	}

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); err != nil {
		t.Errorf("link also in root: %v", err)
	}
}

func TestCheckMakeRunDeps(t *testing.T) {
	t.Parallel()

	m := newMakeRepo(t)
	put(t, m.w, "node_modules/p/real.js", "")

	if err := os.Symlink("../../p", filepath.Join(m.w, "node_modules", "p", "link")); err != nil {
		t.Fatal(err)
	}

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); err != nil {
		t.Errorf("node_modules link: %v", err)
	}

	put(t, m.w, "vendor/a/Makefile", "c:\n")
	put(t, m.w, "vendor/a/b.mk", "c:\n")

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); err != nil {
		t.Errorf("vendor Makefile refused: %v", err)
	}

	put(t, m.w, "Makefile", "include vendor/a/b.mk\n")
	put(t, m.r, "Makefile", "include vendor/a/b.mk\n")

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("include of vendor accepted: %v", err)
	}
}

// Refs and the worktree's git state are never consulted, only the checkout's bytes and a recorded commit verified by hash.
func TestCheckMakeRunSources(t *testing.T) {
	t.Parallel()

	m := newMakeRepo(t)
	put(t, m.w, "Makefile", "a:\n\tid\n")

	err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil)
	if !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), "Makefile") {
		t.Errorf("tampered Makefile accepted: %v", err)
	}

	put(t, m.w, "Makefile", "a:\n")
	put(t, m.w, "sub/y.mk", "c:\n")

	err = CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil)
	if !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), m.r) || !strings.Contains(err.Error(), "y.mk") {
		t.Errorf("extra .mk accepted: %v", err)
	}

	if err = os.RemoveAll(filepath.Join(m.w, "sub")); err != nil {
		t.Fatal(err)
	}

	put(t, m.w, "sub/Makefile", "d:\n")

	err = CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil)
	if !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), "Makefile") {
		t.Errorf("sub/Makefile accepted: %v", err)
	}
}

func blobHash(s string) string {
	sum := sha256.Sum256([]byte(s))

	return hex.EncodeToString(sum[:])
}

// A Makefile or *.mk that patrol applied from a reviewed `.proposed` passes in place of the byte match with r.
func TestCheckMakeRunApplied(t *testing.T) {
	t.Parallel()

	m := newMakeRepo(t)
	put(t, m.w, "Makefile", "a:\n\techo bumped\n")
	put(t, m.w, "x.mk", "b:\n\techo bumped\n")

	applied := map[string][]string{
		"Makefile": {blobHash("zzz"), blobHash("a:\n\techo bumped\n")},
		"x.mk":     {blobHash("b:\n\techo bumped\n")},
	}

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, applied); err != nil {
		t.Errorf("applied Makefile and x.mk refused: %v", err)
	}

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("unrecorded Makefile accepted: %v", err)
	}

	put(t, m.w, "Makefile", "a:\n\techo worker\n")

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, applied); !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), "differs") {
		t.Errorf("edited after apply accepted: %v", err)
	}

	put(t, m.w, "Makefile", "a:\n\techo bumped\n")

	wrongRel := map[string][]string{"x.mk": {blobHash("a:\n\techo bumped\n")}}
	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, wrongRel); !errors.Is(err, ErrArg) {
		t.Errorf("hash recorded for another path accepted: %v", err)
	}
}

func TestCheckMakeRunAppliedIncludes(t *testing.T) {
	t.Parallel()

	m := newMakeRepo(t)
	body := "include evil.sh\na:\n"
	put(t, m.w, "Makefile", body)

	err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, map[string][]string{"Makefile": {blobHash(body)}})
	if !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), "unvetted") {
		t.Errorf("applied Makefile with an unvetted include accepted: %v", err)
	}
}

func TestCheckMakeRunFollowed(t *testing.T) {
	t.Parallel()

	const (
		mk   = "a:\n\techo theirs\n"
		extr = "b:\n\techo theirs\n"
	)

	held := map[string]string{"Makefile": mk, "x.mk": extr, ".env": "A=b c\n"}
	followed := Base(func(rel string) ([]byte, bool, bool) {
		if rel == "lnk" {
			return []byte("/etc/hosts"), true, true
		}

		s, ok := held[rel]

		return []byte(s), false, ok
	})

	fresh := func() makeRepo {
		m := newMakeRepo(t)
		put(t, m.w, "Makefile", mk)
		put(t, m.w, "x.mk", extr)

		return m
	}

	m := fresh()
	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, followed, nil); err != nil {
		t.Errorf("followed files refused: %v", err)
	}

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Errorf("accepted without the followed tip: %v", err)
	}

	refused := map[string]func(w string){
		"edited":       func(w string) { put(t, w, "Makefile", "a:\n\tid\n") },
		"another path": func(w string) { put(t, w, "sub/x.mk", extr) },
		".env":         func(w string) { put(t, w, ".env", "A=b c\n") },
		"symlink": func(w string) {
			if err := os.Symlink("/etc/hosts", filepath.Join(w, "lnk")); err != nil {
				t.Fatal(err)
			}
		},
	}

	for name, change := range refused {
		m = fresh()
		change(m.w)

		if err := CheckMakeRun(t.Context(), m.w, m.r, nil, followed, nil); !errors.Is(err, ErrArg) {
			t.Errorf("%s accepted: %v", name, err)
		}
	}

	m = fresh()
	held["Makefile"] = "include evil.sh\na:\n"
	put(t, m.w, "Makefile", held["Makefile"])

	if err := CheckMakeRun(t.Context(), m.w, m.r, nil, followed, nil); !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), "unvetted") {
		t.Errorf("followed Makefile with an unvetted include accepted: %v", err)
	}
}

// commitIn commits with its own identity, so parallel tests need no environment.
func commitIn(t *testing.T, dir string, args ...string) {
	t.Helper()

	gitIn(t, dir, slices.Concat([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q"}, args)...)
}

const (
	oldMakefile    = "a:\n"
	newMakefile    = "a:\n\techo new\n"
	forgedMakefile = "a:\n\techo forged\n"
)

// baseRepo is a checkout one commit behind: root holds the old files, head is the newer commit, forged a side commit
// with another Makefile.
type baseRepo struct{ root, old, head, forged string }

func newBaseRepo(t *testing.T) baseRepo {
	t.Helper()

	root := t.TempDir()
	gitIn(t, root, "init", "-q", "-b", "main")
	put(t, root, "Makefile", oldMakefile)
	put(t, root, "x.mk", "b:\n")

	if err := os.Symlink("x.mk", filepath.Join(root, "lnk")); err != nil {
		t.Fatal(err)
	}

	gitIn(t, root, "add", "-A")
	commitIn(t, root, "-m", "old")

	b := baseRepo{root: root, old: gitIn(t, root, "rev-parse", "HEAD")}

	gitIn(t, root, "checkout", "-q", "-b", "forged")
	put(t, root, "Makefile", forgedMakefile)
	commitIn(t, root, "-am", "forged")

	b.forged = gitIn(t, root, "rev-parse", "HEAD")

	gitIn(t, root, "checkout", "-q", "main")
	put(t, root, "Makefile", newMakefile)
	put(t, root, "x.mk", "b:\n\techo new\n")
	put(t, root, ".env", "A=b c\n")

	if err := os.Remove(filepath.Join(root, "lnk")); err != nil {
		t.Fatal(err)
	}

	if err := os.Symlink("Makefile", filepath.Join(root, "lnk")); err != nil {
		t.Fatal(err)
	}

	gitIn(t, root, "add", "-A")
	commitIn(t, root, "-m", "new")

	b.head = gitIn(t, root, "rev-parse", "HEAD")

	gitIn(t, root, "checkout", "-q", b.old)

	return b
}

func (b baseRepo) base(t *testing.T, sha string) Base {
	t.Helper()

	base, err := GitBase(t.Context(), b.root, sha)
	if err != nil {
		t.Fatalf("GitBase %s: %v", sha, err)
	}

	return base
}

// snap is a worktree clone made from head: the new files and no edit of its own.
func (b baseRepo) snap(t *testing.T) string {
	t.Helper()

	s := t.TempDir()
	put(t, s, "Makefile", newMakefile)
	put(t, s, "x.mk", "b:\n\techo new\n")

	if err := os.Symlink("Makefile", filepath.Join(s, "lnk")); err != nil {
		t.Fatal(err)
	}

	return s
}

// A checkout behind origin default with older files does not refuse a worktree made from the newer commit.
func TestCheckMakeRunBaseAheadOfCheckout(t *testing.T) {
	t.Parallel()

	b := newBaseRepo(t)
	s := b.snap(t)

	if err := CheckMakeRun(t.Context(), s, b.root, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Fatalf("the checkout alone accepted: %v", err)
	}

	if err := CheckMakeRun(t.Context(), s, b.root, b.base(t, b.head), nil, nil); err != nil {
		t.Fatalf("files of the base refused: %v", err)
	}
}

// An edit of the branch itself matches neither the checkout nor the base.
func TestCheckMakeRunBaseBranchEdit(t *testing.T) {
	t.Parallel()

	b := newBaseRepo(t)
	base := b.base(t, b.head)

	edits := map[string]func(s string){
		"Makefile": func(s string) { put(t, s, "Makefile", "a:\n\tid\n") },
		"x.mk":     func(s string) { put(t, s, "x.mk", "b:\n\tid\n") },
		"sub/y.mk": func(s string) { put(t, s, "sub/y.mk", "c:\n") },
		"lnk": func(s string) {
			if err := os.Remove(filepath.Join(s, "lnk")); err != nil {
				t.Fatal(err)
			}

			if err := os.Symlink("/etc/passwd", filepath.Join(s, "lnk")); err != nil {
				t.Fatal(err)
			}
		},
	}

	for name, edit := range edits {
		s := b.snap(t)
		edit(s)

		if err := CheckMakeRun(t.Context(), s, b.root, base, nil, nil); !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), filepath.Base(name)) {
			t.Errorf("edit of %s accepted: %v", name, err)
		}
	}
}

// A coder with write access to the shared .git can move a ref; the recorded commit still decides.
func TestCheckMakeRunBaseMovedRef(t *testing.T) {
	t.Parallel()

	b := newBaseRepo(t)
	gitIn(t, b.root, "update-ref", "refs/remotes/origin/HEAD", b.forged)

	s := b.snap(t)
	put(t, s, "Makefile", forgedMakefile)

	if err := CheckMakeRun(t.Context(), s, b.root, b.base(t, b.head), nil, nil); !errors.Is(err, ErrArg) || !strings.Contains(err.Error(), "Makefile") {
		t.Fatalf("Makefile of the moved ref accepted: %v", err)
	}
}

// An object file rewritten in .git/objects fails its hash, so what it holds is not the base.
func TestGitBaseForgedObject(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		suffix string // of the revision, in the base commit and in the forged one
		opens  bool
	}{
		"blob":   {":Makefile", true},
		"tree":   {"^{tree}", true},
		"commit": {"", false},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			b := newBaseRepo(t)
			path := func(oid string) string { return filepath.Join(b.root, ".git", "objects", oid[:2], oid[2:]) }

			realOID := gitIn(t, b.root, "rev-parse", b.head+c.suffix)
			fakeOID := gitIn(t, b.root, "rev-parse", b.forged+c.suffix)

			data, err := os.ReadFile(path(fakeOID))
			if err != nil {
				t.Fatal(err)
			}

			if err = os.Remove(path(realOID)); err != nil {
				t.Fatal(err)
			}

			if err = os.WriteFile(path(realOID), data, 0o600); err != nil { //nolint:gosec // the test's own repo
				t.Fatal(err)
			}

			base, err := GitBase(t.Context(), b.root, b.head)
			if !c.opens {
				if err == nil {
					t.Fatal("a forged commit opened")
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			if _, _, ok := base("Makefile"); ok {
				t.Fatal("a forged object was read")
			}

			s := b.snap(t)
			put(t, s, "Makefile", forgedMakefile)

			if err = CheckMakeRun(t.Context(), s, b.root, base, nil, nil); !errors.Is(err, ErrArg) {
				t.Fatalf("Makefile of the forged object accepted: %v", err)
			}
		})
	}
}

// A .env* file equal to the base's passes without envCheck, as one equal to the checkout's does.
func TestCheckMakeRunBaseEnvSame(t *testing.T) {
	t.Parallel()

	b := newBaseRepo(t)
	s := b.snap(t)
	put(t, s, ".env", "A=b c\n")

	if err := CheckMakeRun(t.Context(), s, b.root, nil, nil, nil); !errors.Is(err, ErrArg) {
		t.Fatalf(".env accepted without the base: %v", err)
	}

	if err := CheckMakeRun(t.Context(), s, b.root, b.base(t, b.head), nil, nil); err != nil {
		t.Fatalf(".env of the base refused: %v", err)
	}

	put(t, s, ".env", "A=b d\n")

	if err := CheckMakeRun(t.Context(), s, b.root, b.base(t, b.head), nil, nil); !errors.Is(err, ErrArg) {
		t.Fatalf("edited .env accepted: %v", err)
	}
}

func TestCheckSQL(t *testing.T) {
	t.Parallel()

	for _, ok := range []string{
		"SELECT count(*) FROM applications WHERE secret_id IS NULL",
		"select id, 'a--b' from t where note = 'it''s do not set' limit 5;",
		"SELECT 1 OFFSET 2",
		"WITH x AS (SELECT 1) SELECT * FROM x",
	} {
		if err := CheckSQL(ok); err != nil {
			t.Errorf("CheckSQL(%q) = %v, want accepted", ok, err)
		}
	}

	for name, sql := range map[string]string{
		"update":         "UPDATE applications SET secret_id = 1",
		"delete":         "delete from t",
		"insert":         "INSERT INTO t VALUES (1)",
		"cte write":      "WITH d AS (DELETE FROM t RETURNING *) SELECT * FROM d",
		"set read only":  "SET default_transaction_read_only = off",
		"set config":     "SELECT set_config('default_transaction_read_only', 'off', false)",
		"read write":     "SELECT 1; BEGIN READ WRITE",
		"two statements": "SELECT 1; SELECT 2",
		"comment":        "SELECT 1 -- x",
		"block comment":  "SELECT /* x */ 1",
		"backslash":      "SELECT 1\n\\! ls",
		"dollar":         "SELECT $$x$$",
		"escape string":  "SELECT E'x'",
		"quoted ident":   `SELECT "a" FROM t`,
		"unclosed":       "SELECT 'x",
		"copy":           "COPY t TO STDOUT",
		"empty":          "  ;",
	} {
		if err := CheckSQL(sql); !errors.Is(err, ErrArg) {
			t.Errorf("%s: CheckSQL(%q) = %v, want refused", name, sql, err)
		}
	}
}

func TestCheckScriptAcceptsAnySQL(t *testing.T) {
	t.Parallel()

	for _, ok := range []string{
		"CREATE TABLE x (a int)",
		"DROP TABLE t; ALTER TABLE u ADD COLUMN b int;",
		"TRUNCATE t; INSERT INTO t VALUES (1) -- one\n",
		"/* c */ SET search_path = x; SELECT 1",
		"CREATE FUNCTION f() RETURNS int LANGUAGE sql AS $$ SELECT 1; $$;\nSELECT f()",
	} {
		if err := CheckScript(ok); err != nil {
			t.Errorf("CheckScript(%q) = %v, want accepted", ok, err)
		}
	}

	for name, sql := range map[string]string{"empty": "", "spaces": " \n", "semicolons": " ; ;", "nul": "SELECT 1\x00"} {
		if err := CheckScript(sql); !errors.Is(err, ErrArg) {
			t.Errorf("%s: CheckScript(%q) = %v, want refused", name, sql, err)
		}
	}
}

func TestSQLArgvWriteUsesCommand(t *testing.T) {
	t.Parallel()

	script := "CREATE TABLE t (a int); INSERT INTO t VALUES (1)"

	rw, err := SQLArgv("kind-dev", "core", "demo-db", "core", "app", script, true)
	if err != nil {
		t.Fatal(err)
	}

	got := pgOptions(rw)
	if strings.Contains(got, "default_transaction_read_only") ||
		!strings.Contains(got, "statement_timeout=30s") || !strings.Contains(got, "standard_conforming_strings=on") {
		t.Errorf("write PGOPTIONS %q", got)
	}

	if n := len(rw); rw[n-2] != "-c" || rw[n-1] != script || strings.Contains(strings.Join(rw, " "), "-f -") {
		t.Errorf("write argv tail %v, want -c SCRIPT and no -f -", rw)
	}

	if err = second(SQLArgv("kind-dev", "core", "db", "x; y", "app", script, true)); !errors.Is(err, ErrArg) {
		t.Errorf("bad db with write: %v, want refused", err)
	}
}

func TestSQLArgvPgName(t *testing.T) {
	t.Parallel()

	argv, err := SQLArgv("kind-dev", "core", "demo-db", "demo-api", "demo-api", "", false)
	if err != nil {
		t.Fatal(err)
	}

	want := "-U demo-api -d demo-api -f -"
	if got := strings.Join(argv, " "); !strings.HasSuffix(got, want) {
		t.Errorf("argv %q, want suffix %q", got, want)
	}

	for _, v := range []string{"-x", "--all"} {
		if err = second(SQLArgv("kind-dev", "core", "demo-db", v, "app", "", false)); !errors.Is(err, ErrArg) {
			t.Errorf("db %q: %v, want refused", v, err)
		}

		if err = second(SQLArgv("kind-dev", "core", "demo-db", "app", v, "", false)); !errors.Is(err, ErrArg) {
			t.Errorf("user %q: %v, want refused", v, err)
		}
	}
}

func TestSQLArgvWriteRefusesNonKind(t *testing.T) {
	t.Parallel()

	for _, kctx := range []string{"stage", "prod-eu", "xkind-dev"} {
		if err := second(SQLArgv(kctx, "core", "demo-db", "core", "app", "SELECT 1", true)); !errors.Is(err, ErrArg) {
			t.Errorf("write on %q: %v, want refused", kctx, err)
		}

		if err := second(SQLArgv(kctx, "core", "demo-db", "core", "app", "", false)); err != nil {
			t.Errorf("read-only on %q: %v, want built", kctx, err)
		}
	}
}

func TestExecArgv(t *testing.T) {
	t.Parallel()

	got, err := ExecArgv("kind-dev", "ns1", "core", []string{"bin/console", "x:y", "--period=d"}, false)
	want := []string{"kubectl", "--context=kind-dev", "--namespace=ns1", "exec", "deploy/core", "--", "bin/console", "x:y", "--period=d"}

	if err != nil || !slices.Equal(got, want) {
		t.Errorf("ExecArgv = %v, %v; want %v", got, err, want)
	}

	got, err = ExecArgv("kind-dev", "ns1", "core", []string{"php"}, true)
	want = []string{"kubectl", "--context=kind-dev", "--namespace=ns1", "exec", "-i", "deploy/core", "--", "php"}

	if err != nil || !slices.Equal(got, want) {
		t.Errorf("ExecArgv with stdin = %v, %v; want %v", got, err, want)
	}

	got, err = RedisArgv("kind-dev", "ns1", "core-redis", []string{"GET", "k"})
	want = []string{"kubectl", "--context=kind-dev", "--namespace=ns1", "exec", "deploy/core-redis", "--", "redis-cli", "GET", "k"}

	if err != nil || !slices.Equal(got, want) {
		t.Errorf("RedisArgv = %v, %v; want %v", got, err, want)
	}

	for name, f := range map[string]func(kctx, deploy string, cmd []string) ([]string, error){
		"exec": func(kctx, deploy string, cmd []string) ([]string, error) {
			return ExecArgv(kctx, "ns1", deploy, cmd, false)
		},
		"redis": func(kctx, deploy string, cmd []string) ([]string, error) { return RedisArgv(kctx, "ns1", deploy, cmd) },
	} {
		for _, c := range []struct {
			kctx, deploy string
			cmd          []string
		}{
			{"stage", "core", []string{"get"}},
			{"xkind-dev", "core", []string{"get"}},
			{"kind-dev", "Bad Name", []string{"get"}},
			{"kind-dev", "core", nil},
		} {
			if _, err := f(c.kctx, c.deploy, c.cmd); !errors.Is(err, ErrArg) {
				t.Errorf("%s %+v: %v, want refused", name, c, err)
			}
		}
	}
}

func TestCheckRedis(t *testing.T) {
	t.Parallel()

	for w := range strings.FieldsSeq("flushall FLUSHDB Config shutdown debug blpop brpop subscribe monitor acl save eval EVALSHA fcall script function -n -u --raw") {
		if err := CheckRedis([]string{w, "x"}); !errors.Is(err, ErrArg) {
			t.Errorf("%s: %v, want refused", w, err)
		}
	}

	for w := range strings.FieldsSeq("get set del exists ttl keys") {
		if err := CheckRedis([]string{w, "k"}); err != nil {
			t.Errorf("%s: %v, want accepted", w, err)
		}
	}
}

func TestSQLArgvReadOnlyUnchanged(t *testing.T) {
	t.Parallel()

	ro, err := SQLArgv("kind-dev", "core", "demo-db", "core", "app", "", false)
	if err != nil {
		t.Fatal(err)
	}

	if got := pgOptions(ro); !strings.Contains(got, "default_transaction_read_only=on") ||
		!strings.Contains(got, "statement_timeout=30s") || !strings.Contains(got, "standard_conforming_strings=on") {
		t.Errorf("read-only PGOPTIONS %q", got)
	}

	if n := len(ro); ro[n-2] != "-f" || ro[n-1] != "-" {
		t.Errorf("read-only argv tail %v, want -f -", ro)
	}
}

func pgOptions(argv []string) string {
	for _, a := range argv {
		if strings.HasPrefix(a, "PGOPTIONS=") {
			return a
		}
	}

	return ""
}

func TestDBDefault(t *testing.T) {
	t.Parallel()

	for deploy, want := range map[string]string{
		"core-postgres": "core", "demo-db": "postgres", "postgres": "postgres", "-postgres": "postgres", "": "postgres",
	} {
		if got := DBDefault(deploy); got != want {
			t.Errorf("DBDefault(%q) = %q, want %q", deploy, got, want)
		}
	}
}

func TestSQLInputReadOnly(t *testing.T) {
	t.Parallel()

	if got, want := SQLInput(" SELECT 1;; "), "BEGIN TRANSACTION READ ONLY;\nSELECT 1;\nROLLBACK;\n"; got != want {
		t.Errorf("read input %q, want %q", got, want)
	}
}

func TestLogsArgvJob(t *testing.T) {
	t.Parallel()

	argv, err := LogsArgv("kind-dev", "core", "migrations", "", 0, true)
	if err != nil {
		t.Fatal(err)
	}

	want := "kubectl --context=kind-dev --namespace=core logs job/migrations --since=5m --tail=200"
	if got := strings.Join(argv, " "); got != want {
		t.Errorf("logs job %q, want %q", got, want)
	}
}

func TestFailedMigrations(t *testing.T) {
	t.Parallel()

	job := func(name, kind, status string) string {
		return `{"metadata":{"name":"` + name + `"},"status":{"conditions":[{"type":"` + kind + `","status":"` + status + `"}]}}`
	}

	list := `{"items":[` + strings.Join([]string{
		job("core-migrations", "Failed", "True"),
		job("done-migrations", "Complete", "True"),
		job("retry-migrations", "Failed", "False"),
		job("core-seeds", "Failed", "True"),
		`{"metadata":{"name":"run-migrations"},"status":{"active":1}}`,
	}, ",") + `]}`

	got, err := FailedMigrations([]byte(list))
	if err != nil || !slices.Equal(got, []string{"core-migrations"}) {
		t.Errorf("FailedMigrations = %v, %v", got, err)
	}

	if _, err = FailedMigrations([]byte("no resources")); err == nil {
		t.Error("bad JSON accepted")
	}
}

func TestJobArgv(t *testing.T) {
	t.Parallel()

	base := []string{"kubectl", "--context=kind-dev", "--namespace=core"}

	got, err := JobsArgv("kind-dev", "core")
	checkArgv(t, "jobs", got, err, append(slices.Clone(base), "get", "jobs", "-o", "json"))

	got, err = DeleteJobsArgv("kind-dev", "core", []string{"a-migrations", "b-migrations"})
	checkArgv(t, "delete", got, err, append(slices.Clone(base),
		"delete", "job", "a-migrations", "b-migrations", "--ignore-not-found", "--wait=true", "--timeout=180s"))

	for name, err := range map[string]error{
		"flag as job":      second(DeleteJobsArgv("kind-dev", "core", []string{"--all"})),
		"no jobs":          second(DeleteJobsArgv("kind-dev", "core", nil)),
		"non-kind context": second(DeleteJobsArgv("stage", "core", []string{"a-migrations"})),
		"flag as ns":       second(JobsArgv("kind-dev", "-A")),
	} {
		if !errors.Is(err, ErrArg) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}
}

func TestParseNamespace(t *testing.T) {
	t.Parallel()

	const created = "2026-01-02T03:04:05Z"

	for out, want := range map[string]NamespaceState{
		"":                       {},
		"Active " + created:      {Exists: true, Created: created},
		"Terminating " + created: {Exists: true, Terminating: true, Created: created},
	} {
		if got := ParseNamespace(out); got != want {
			t.Errorf("ParseNamespace(%q) = %+v, want %+v", out, got, want)
		}
	}
}

func TestKubeArgv(t *testing.T) {
	t.Parallel()

	join := func(a []string, err error) string {
		t.Helper()

		if err != nil {
			t.Fatal(err)
		}

		return strings.Join(a, " ")
	}

	base := "kubectl --context=kind-dev --namespace=core "

	for want, got := range map[string]string{
		"rollout status deploy/api --timeout=180s":                   join(WaitArgv("kind-dev", "core", "api")),
		"wait --for=condition=Available deploy --all --timeout=180s": join(WaitArgv("kind-dev", "core", "")),
		"get deploy/api --ignore-not-found -o name":                  join(ExistsArgv("kind-dev", "core", "api")),
	} {
		if got != base+want {
			t.Errorf("argv %q, want %q", got, base+want)
		}
	}

	if got := join(NamespaceArgv("kind-dev", "core")); got !=
		"kubectl --context=kind-dev get namespace core -o jsonpath={.status.phase} {.metadata.creationTimestamp}" {
		t.Errorf("namespace %q", got)
	}

	if got := join(LogsArgv("kind-dev", "core", "api", "", 0, false)); got != base+"logs deploy/api --since=5m --tail=200" {
		t.Errorf("logs %q", got)
	}

	if got := join(ForwardArgv("kind-dev", "core", "api", []int{18080, 18081}, []int{80, 8080})); got != base+
		"port-forward --address 127.0.0.1 svc/api 18080:80 18081:8080" {
		t.Errorf("forward %q", got)
	}

	sql := join(SQLArgv("kind-dev", "core", "demo-db", "core", "app", "", false))
	if !strings.HasPrefix(sql, base+"exec -i deploy/demo-db -- env PGOPTIONS=-c default_transaction_read_only=on") ||
		!strings.HasSuffix(sql, "-U app -d core -f -") {
		t.Errorf("sql %q", sql)
	}

	for name, err := range map[string]error{
		"flag as service":           second(WaitArgv("kind-dev", "core", "--all")),
		"flag as namespace":         second(WaitArgv("kind-dev", "-A", "api")),
		"flag as context":           second(WaitArgv("--kubeconfig=x", "core", "api")),
		"exists: flag as service":   second(ExistsArgv("kind-dev", "core", "--all")),
		"exists: flag as namespace": second(ExistsArgv("kind-dev", "-A", "api")),
		"exists: flag as context":   second(ExistsArgv("--kubeconfig=x", "core", "api")),
		"exists: no service":        second(ExistsArgv("kind-dev", "core", "")),
		"bad since":                 second(LogsArgv("kind-dev", "core", "api", "5m --previous", 0, false)),
		"big tail":                  second(LogsArgv("kind-dev", "core", "api", "", MaxTail+1, false)),
		"bad job":                   second(LogsArgv("kind-dev", "core", "x; y", "", 0, true)),
		"bad job since":             second(LogsArgv("kind-dev", "core", "migrations", "5m --previous", 0, true)),
		"big job tail":              second(LogsArgv("kind-dev", "core", "migrations", "", MaxTail+1, true)),
		"bad port":                  second(ForwardArgv("kind-dev", "core", "api", []int{0}, []int{80})),
		"unbalanced ports":          second(ForwardArgv("kind-dev", "core", "api", []int{18080}, []int{80, 81})),
		"bad db":                    second(SQLArgv("kind-dev", "core", "db", "x; y", "app", "", false)),
	} {
		if !errors.Is(err, ErrArg) {
			t.Errorf("%s: %v, want refused", name, err)
		}
	}

	if err := second(LogsArgv("kind-dev", "core", "api", "", MaxTail+1, false)); !strings.Contains(err.Error(), "1-2000") {
		t.Errorf("big tail: %v, want the allowed range", err)
	}
}

func second(_ []string, err error) error { return err }

func TestFreePorts(t *testing.T) {
	t.Parallel()

	c := &Config{Ports: Ports{First: 18080, Last: 18099}}

	ports, err := c.FreePorts(t.Context(), 3)
	if err != nil || len(ports) != 3 {
		t.Fatalf("FreePorts = %v, %v", ports, err)
	}

	for _, p := range ports {
		if p < 18080 || p > 18099 {
			t.Errorf("port %d outside the range", p)
		}
	}

	if _, err = (&Config{Ports: Ports{First: 18080, Last: 18080}}).FreePorts(t.Context(), 2); !errors.Is(err, ErrArg) {
		t.Errorf("more ports than the range holds: %v", err)
	}
}

func TestConfigQuery(t *testing.T) {
	t.Parallel()

	c := &Config{Makefile: dc.Makefile, Ports: Ports{First: 18080, Last: 18099}, Values: "v.yaml", Queries: map[string]Query{
		"fields": {Target: "stage", Service: "demo", Args: []string{"system", "action"},
			SQL: "SELECT name FROM f WHERE system = '{system}' AND action = '{action}'"},
		"aimless": {Service: "demo", SQL: "SELECT 1"},
	}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}

	target, sql, err := c.Query("fields", []string{"acmepay", "picture"})
	if want := "SELECT name FROM f WHERE system = 'acmepay' AND action = 'picture'"; err != nil || target != "stage/demo" || sql != want {
		t.Fatalf("got %q %q %v, want stage/demo %q", target, sql, err, want)
	}

	query := func(name string, values ...string) error {
		_, _, e := c.Query(name, values)

		return e
	}

	for name, call := range map[string]func() error{
		"an unknown name":    func() error { return query("nope") },
		"an empty target":    func() error { return query("aimless") },
		"too few values":     func() error { return query("fields", "a") },
		"too many values":    func() error { return query("fields", "a", "b", "c") },
		"a quote":            func() error { return query("fields", "a'b", "c") },
		"a space":            func() error { return query("fields", "a b", "c") },
		"a leading brace":    func() error { return query("fields", "{x}", "c") },
		"an upper-case word": func() error { return query("fields", "A", "c") },
	} {
		if err := call(); !errors.Is(err, ErrArg) {
			t.Errorf("%s: %v, want ErrArg", name, err)
		}
	}

	for name, q := range map[string]Query{
		"an unquoted placeholder": {Service: "demo", Args: []string{"a"}, SQL: "SELECT {a}"},
		"an unlisted placeholder": {Service: "demo", Args: []string{"a"}, SQL: "SELECT '{a}', '{b}'"},
		"an unused arg":           {Service: "demo", Args: []string{"a", "b"}, SQL: "SELECT '{a}'"},
		"a bad service":           {Service: "D E M O", Args: nil, SQL: "SELECT 1"},
		"a bad target":            {Target: "stage/demo", Service: "demo", SQL: "SELECT 1"},
	} {
		bad := &Config{Makefile: dc.Makefile, Ports: Ports{First: 1, Last: 2}, Values: "v.yaml", Queries: map[string]Query{"x": q}}
		if err := bad.Validate(); !errors.Is(err, ErrArg) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
}

func TestUIReadyFollowsTheSetting(t *testing.T) {
	t.Parallel()

	var none *Config

	if got := none.UIReady(); got != UIReadyTimeout {
		t.Errorf("a nil config waits %s, want %s", got, UIReadyTimeout)
	}

	if got := DefaultConfig().UIReady(); got != UIReadyTimeout {
		t.Errorf("the default config waits %s, want %s", got, UIReadyTimeout)
	}

	if got := (&Config{UIReadyTimeout: time.Minute}).UIReady(); got != time.Minute {
		t.Errorf("a set config waits %s, want 1m", got)
	}
}

func TestDownTimeoutIsConfigured(t *testing.T) {
	t.Parallel()

	var none *Config

	if none.Down() != DownTimeout || (&Config{}).Down() != DownTimeout {
		t.Errorf("an unset down_timeout is %v, want %v", (&Config{}).Down(), DownTimeout)
	}

	if got := (&Config{DownTimeout: 5 * time.Minute}).Down(); got != 5*time.Minute {
		t.Errorf("down_timeout %v, want 5m", got)
	}
}
