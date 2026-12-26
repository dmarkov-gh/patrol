package remote

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/journal"
	"patrol/internal/paths"
	"patrol/internal/remote"
	"patrol/internal/remote/remotetest"
	"patrol/internal/store"
	"patrol/internal/store/storetest"
	"patrol/internal/testkit"
	"patrol/internal/web"
	"patrol/sdk"
	sdkremote "patrol/sdk/remote"
	"patrol/sdk/sdktest"
)

// host is a features.Host over one database and a page server that keeps its job problems; the rest is nil.
type host struct {
	features.Host

	db  *sql.DB
	web *web.Server

	mu       sync.Mutex
	problems map[string]string

	// kept are the asks the deputy keeps.
	kept map[int64]bool
}

func (h *host) DeputyKeeps(_ context.Context, ask, _ int64) bool { return h.kept[ask] }

func TestNotifyHolds(t *testing.T) {
	t.Parallel()

	r := &Remote{h: &host{kept: map[int64]bool{1: true, 3: true, 4: true, 5: true}}}
	rows := []sdkremote.Row{
		{ID: 1, ItemKind: itemIssue, Kind: kindQuestion},
		{ID: 2, ItemKind: itemIssue, Kind: kindQuestion},
		{ID: 3, ItemKind: itemIssue, Kind: "action"},
		{ID: 4, ItemKind: "part", Kind: kindQuestion},
		{ID: 5, ItemKind: "review", Kind: kindQuestion},
	}

	r.hold(t.Context(), rows)

	for i := range rows {
		if want := rows[i].ID == 1; rows[i].Held != want {
			t.Errorf("row %d held %t, want %t", rows[i].ID, rows[i].Held, want)
		}
	}
}

func (h *host) Store(string) *sdk.Store { return sdktest.OwnStore(Name, h.db) }
func (h *host) Web() *web.Server        { return h.web }
func (h *host) Push(...string)          {}
func (h *host) Live(string) bool        { return true }

func (h *host) Dismiss(key string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	delete(h.problems, key)
}

func (h *host) Failf(_ context.Context, key, format string, args ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.problems[key] = fmt.Sprintf(format, args...)
}

func (h *host) problem(key string) string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.problems[key]
}

// fakeCLI answers serve status with out and keeps the last status call; the commands that change serve are kept in cmds
// and answered with changeErr. status answers with the backend state; err fails both reads, reads counting serve's.
type fakeCLI struct {
	mu        sync.Mutex
	backend   string
	reads     int
	out       string
	err       error
	changeErr error
	call      []string
	env       []string
	cmds      []string
}

func (f *fakeCLI) run(_ context.Context, env []string, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if args[0] == "status" {
		return []byte(`{"BackendState":"` + f.backend + `"}`), f.err
	}

	if slices.Contains(args, "status") {
		f.call, f.env = append([]string{name}, args...), env
		f.reads++

		return []byte(f.out), f.err
	}

	f.cmds = append(f.cmds, strings.Join(args, " "))

	if !slices.Contains(env, "TAILSCALE_BE_CLI=1") {
		return nil, errors.New("no TAILSCALE_BE_CLI")
	}

	return nil, f.changeErr
}

func (f *fakeCLI) setBackend(state string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.backend = state
}

func (f *fakeCLI) statusReads() int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.reads
}

func (f *fakeCLI) changes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Clone(f.cmds)
}

func (f *fakeCLI) setChangeErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.changeErr = err
}

// serveConfig is serve status JSON forwarding testHost to proxy, with extra top-level members.
func serveConfig(proxy, extra string) string {
	return `{"TCP":{"443":{"HTTPS":true}},"Web":{"` + testHost + `:443":{"Handlers":{"/":{"Proxy":"` + proxy + `"}}}}` + extra + `}`
}

func (f *fakeCLI) answer(out string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.out, f.err = out, err
}

const (
	testHost = "phone-mac.example.ts.net"
	testCLI  = "/opt/tailscale/bin/tailscale"
)

// freeAddr is a loopback addr nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()

	var lc net.ListenConfig

	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}

	return addr
}

func newRemote(t *testing.T, hostname string) (*Remote, *host, *fakeCLI) {
	t.Helper()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	srv, err := web.New(&web.Config{Addr: "127.0.0.1:1"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	h := &host{db: db, web: srv, problems: map[string]string{}}
	cli := &fakeCLI{out: "{}"}
	sec := &Section{Transport: TransportServe, Addr: freeAddr(t), Host: hostname, CLI: testCLI}
	r := New(h, sec, t.TempDir())
	r.t = newServe(sec, cli.run)
	fakeMac(r)

	return r, h, cli
}

// start runs the loop until the test ends.
func start(t *testing.T, r *Remote) {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})

	go func() {
		defer close(done)

		_ = r.run(ctx)
	}()

	t.Cleanup(func() {
		cancel()
		<-done
	})
}

// switchTo sets the user's switch of remote and tells the loop.
func switchTo(t *testing.T, r *Remote, h *host, on bool) {
	t.Helper()

	q := `INSERT INTO feature_off (feature) VALUES (?)`
	if on {
		q = `DELETE FROM feature_off WHERE feature = ?`
	}

	if _, err := h.db.ExecContext(t.Context(), q, Name); err != nil {
		t.Fatal(err)
	}

	r.wake()
}

func kinds(t *testing.T, db *sql.DB, kind string) []journal.Event {
	t.Helper()

	evs, err := journal.List(t.Context(), db, &journal.Query{Kinds: []string{kind}})
	if err != nil {
		t.Fatal(err)
	}

	return evs
}

// status is the status of a GET on addr, 0 when nothing answers.
func status(t *testing.T, addr string) int {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+"/patrol", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}

	_ = resp.Body.Close()

	return resp.StatusCode
}

func TestRemoteFollowsSwitch(t *testing.T) {
	t.Parallel()

	for _, c := range []struct {
		name, host string
		userOff    bool
	}{{"no host", "", false}, {"user off", testHost, true}} {
		r, h, _ := newRemote(t, c.host)
		if c.userOff {
			switchTo(t, r, h, false)
		}

		start(t, r)

		r.wake()
		testkit.Eventually(t, c.name+": the loop reads the switch", func() bool { return len(r.switched) == 0 })

		if got := status(t, r.sec.Addr); got != 0 || r.View().State != StateOff || len(kinds(t, h.db, sdkremote.KindUp)) > 0 {
			t.Errorf("%s: the addr answers %d, view %+v", c.name, got, r.View())
		}
	}

	r, h, cli := newRemote(t, testHost)
	enable := "serve --bg --https=443 http://" + r.sec.Addr

	start(t, r)

	testkit.Eventually(t, "the listener refuses", func() bool { return status(t, r.sec.Addr) == http.StatusForbidden })
	testkit.Eventually(t, "serve checked", func() bool { return r.View().Serve != "" })

	if got := cli.changes(); !slices.Equal(got, []string{enable}) {
		t.Errorf("switch on ran %v", got)
	}

	ups := kinds(t, h.db, sdkremote.KindUp)
	if len(ups) != 1 {
		t.Fatalf("up events %+v", ups)
	}

	var up map[string]string
	if err := json.Unmarshal(ups[0].Payload, &up); err != nil || up["host"] != testHost || up["addr"] != r.sec.Addr {
		t.Errorf("up payload %s: %v", ups[0].Payload, err)
	}

	switchTo(t, r, h, false)
	testkit.Eventually(t, "switched off", func() bool { return r.View().State == StateOff && status(t, r.sec.Addr) == 0 })

	if len(kinds(t, h.db, sdkremote.KindDown)) != 1 {
		t.Error("no remote.down event")
	}

	if got := cli.changes(); !slices.Equal(got, []string{enable}) {
		t.Errorf("switch off with no serve ran %v", got)
	}

	cli.answer(serveConfig("http://"+r.sec.Addr, ""), nil)
	tailnetSwitch(t, r, h, cli)
}

// tailnetSwitch turns the feature, off now, back on, then the tailnet entry on and off by its commands.
func tailnetSwitch(t *testing.T, r *Remote, h *host, cli *fakeCLI) {
	t.Helper()

	enable, disable := "serve --bg --https=443 http://"+r.sec.Addr, "serve --https=443 off"

	switchTo(t, r, h, true)
	testkit.Eventually(t, "the loop reads the switch", func() bool { return len(r.switched) == 0 })
	staysOff(t, r, "the feature back on")

	cmds := commands(r)
	run := func(cmd string) {
		t.Helper()

		if _, err := cmds[cmd](t.Context(), ""); err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
	}

	run(CmdTailnetOn)
	testkit.Eventually(t, "listening again", func() bool {
		return status(t, r.sec.Addr) == http.StatusForbidden && r.View().Serve == sdkremote.VerdictOK
	})

	run(CmdTailnetOff)
	testkit.Eventually(t, "the entry off", func() bool { return r.View().State == StateOff && status(t, r.sec.Addr) == 0 })

	if got := cli.changes(); !slices.Equal(got, []string{enable, disable}) {
		t.Errorf("switch off with own serve ran %v", got)
	}

	// The same run directory after a restart.
	again := New(h, r.sec, filepath.Dir(r.offMark))
	if again.on(t.Context()) {
		t.Error("the entry is on after a restart")
	}

	if v, err := again.board(t.Context()); err != nil || v.Enabled {
		t.Errorf("the block after a restart: enabled %v, %v", v.Enabled, err)
	}

	bare, _, _ := newRemote(t, "")
	if _, err := commands(bare)[CmdTailnetOn](t.Context(), ""); err == nil {
		t.Error("the entry turned on with no host")
	}
}

// commands are the module's command runs by name.
func commands(r *Remote) map[string]func(context.Context, string) (bool, error) {
	m := r.Module()
	runs := map[string]func(context.Context, string) (bool, error){}

	for i := range m.Commands {
		runs[m.Commands[i].Name] = m.Commands[i].Run
	}

	return runs
}

// staysOff fails when the loop opened the tailnet entry.
func staysOff(t *testing.T, r *Remote, when string) {
	t.Helper()

	if v, err := r.board(t.Context()); err != nil || v.Enabled || r.on(t.Context()) || status(t, r.sec.Addr) != 0 {
		t.Errorf("%s: the entry is on: %+v, %v", when, v, err)
	}
}

func TestServeCommandsTouchOwnTargetOnly(t *testing.T) {
	t.Parallel()

	// own and funnel forward to the remote's own addr; atStart and afterClose name the commands run by then: "on" or "off".
	own := func(addr string) string { return serveConfig("http://"+addr, "") }
	elsewhere := func(string) string { return serveConfig("http://127.0.0.1:3000", "") }
	funnel := func(addr string) string {
		return serveConfig("http://"+addr, `,"AllowFunnel":{"`+testHost+`:443":true}`)
	}

	for _, c := range []struct {
		name       string
		out        func(addr string) string
		userOff    bool
		atStart    []string
		afterClose []string
	}{
		{name: "missing", out: func(string) string { return "{}" }, atStart: []string{"on"}, afterClose: []string{"on"}},
		{name: "own", out: own, afterClose: []string{"off"}},
		{name: "elsewhere", out: elsewhere},
		{name: "funnel", out: funnel},
		{name: "stale own", out: own, userOff: true, atStart: []string{"off"}, afterClose: []string{"off"}},
		{name: "stale elsewhere", out: elsewhere, userOff: true},
	} {
		r, h, cli := newRemote(t, testHost)
		cmd := map[string]string{"on": "serve --bg --https=443 http://" + r.sec.Addr, "off": "serve --https=443 off"}

		cli.answer(c.out(r.sec.Addr), nil)

		if c.userOff {
			switchTo(t, r, h, false)
		}

		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})

		go func() {
			defer close(done)

			_ = r.run(ctx)
		}()

		if c.userOff {
			r.wake()
			testkit.Eventually(t, c.name+": the loop reads the switch", func() bool { return len(r.switched) == 0 })
		} else {
			testkit.Eventually(t, c.name+": serve checked", func() bool { return r.View().Serve != "" })
		}

		want := func(names []string) []string {
			cmds := make([]string, 0, len(names))
			for _, n := range names {
				cmds = append(cmds, cmd[n])
			}

			return cmds
		}

		if got := cli.changes(); !slices.Equal(got, want(c.atStart)) {
			t.Errorf("%s: at start ran %v, want %v", c.name, got, c.atStart)
		}

		cancel()
		<-done

		if got := cli.changes(); !slices.Equal(got, want(c.afterClose)) {
			t.Errorf("%s: after close ran %v, want %v", c.name, got, c.afterClose)
		}

		if got := status(t, r.sec.Addr); got != 0 {
			t.Errorf("%s: the addr answers %d after close", c.name, got)
		}
	}
}

func TestConfirmMinutes(t *testing.T) {
	t.Parallel()

	if got := DefaultSection().ConfirmMinutes; got != 30 {
		t.Errorf("default %d, want 30", got)
	}

	for minutes, ok := range map[int]bool{-1: false, 0: true, 10: true, 30: true, 31: false} {
		sec := DefaultSection()
		sec.ConfirmMinutes = minutes

		if err := sec.Validate(); (err == nil) != ok {
			t.Errorf("%d minutes: %v, want accepted %v", minutes, err, ok)
		}
	}
}

func TestPushContact(t *testing.T) {
	t.Parallel()

	if got := DefaultSection().PushContact; got != "mailto:patrol@example.com" {
		t.Errorf("default %q", got)
	}

	for contact, ok := range map[string]bool{
		"mailto:patrol@example.com": true, "https://example.com/patrol": true,
		"": false, "patrol@example.com": false, "mailto:": false, "mailto:patrol": false, "mailto:Patrol <patrol@example.com>": false,
		"http://example.com": false, "https://": false, "https:example.com": false, "https://:443": false,
	} {
		sec := DefaultSection()
		sec.PushContact = contact

		if err := sec.Validate(); (err == nil) != ok {
			t.Errorf("%q: %v, want accepted %v", contact, err, ok)
		}
	}
}

func TestServeVerdicts(t *testing.T) {
	t.Parallel()

	r, h, cli := newRemote(t, testHost)
	start(t, r)

	testkit.Eventually(t, "the first check", func() bool { return r.View().Serve == sdkremote.VerdictMissing })

	v := r.View()
	if v.On != testCLI+" serve --bg --https=443 http://"+r.sec.Addr || v.Off != testCLI+" serve --https=443 off" {
		t.Errorf("commands %q, %q", v.On, v.Off)
	}

	cli.mu.Lock()
	call, env := cli.call, cli.env
	cli.mu.Unlock()

	if !slices.Equal(call, []string{testCLI, "serve", "status", "--json"}) || !slices.Contains(env, "TAILSCALE_BE_CLI=1") {
		t.Errorf("ran %v", call)
	}

	cfg := `{"TCP":{"443":{"HTTPS":true}},"Web":{"` + testHost + `:443":{"Handlers":{"/":{"Proxy":"%s"}}}}%s}`

	for _, c := range []struct {
		name, out string
		err       error
		want      string
	}{
		{name: "missing", out: "{}", want: sdkremote.VerdictMissing},
		{name: "elsewhere", out: fmt.Sprintf(cfg, "http://127.0.0.1:3000", ""), want: sdkremote.VerdictElsewhere},
		{name: "funnel", out: fmt.Sprintf(cfg, "http://"+r.sec.Addr, `,"AllowFunnel":{"`+testHost+`:443":true}`),
			want: sdkremote.VerdictFunnel},
		{name: "unreadable", out: "not json", want: sdkremote.VerdictUnknown},
		{name: "cli fails", err: errors.New("exit status 1"), want: sdkremote.VerdictUnknown},
		{name: "ok", out: fmt.Sprintf(cfg, "http://"+r.sec.Addr, ""), want: sdkremote.VerdictOK},
	} {
		cli.answer(c.out, c.err)
		r.check(t.Context())

		if got := r.View().Serve; got != c.want {
			t.Errorf("%s: serve %q, want %q", c.name, got, c.want)
		}

		if raised := h.problem(problemServe) != ""; raised != (c.want != sdkremote.VerdictOK) {
			t.Errorf("%s: problem %q", c.name, h.problem(problemServe))
		}

		if got := status(t, r.sec.Addr); got != http.StatusForbidden {
			t.Errorf("%s: the listener answers %d", c.name, got)
		}
	}

	before := len(cli.changes())

	for _, out := range []string{fmt.Sprintf(cfg, "http://127.0.0.1:3000", ""),
		fmt.Sprintf(cfg, "http://"+r.sec.Addr, `,"AllowFunnel":{"`+testHost+`:443":true}`)} {
		cli.answer(out, nil)
		r.check(t.Context())
	}

	if got := len(cli.changes()); got != before {
		t.Errorf("elsewhere and funnel ran %d serve commands", got-before)
	}

	cli.answer("{}", nil)
	cli.setChangeErr(errors.New("access denied"))
	r.check(t.Context())

	if p := h.problem(problemServe); !strings.Contains(p, "access denied") || r.View().Serve != sdkremote.VerdictMissing {
		t.Errorf("failed enable: problem %q, serve %q", p, r.View().Serve)
	}

	if got := status(t, r.sec.Addr); got != http.StatusForbidden {
		t.Errorf("failed enable: the listener answers %d", got)
	}
}

func TestRemoteTailscaleStopped(t *testing.T) {
	t.Parallel()

	r, h, cli := newRemote(t, testHost)
	r.every = 10 * time.Millisecond
	cli.answer(serveConfig("http://"+r.sec.Addr, ""), nil)
	start(t, r)

	testkit.Eventually(t, "serve checked", func() bool { return r.View().Serve == sdkremote.VerdictOK })

	stoppedOff := func(when string) {
		t.Helper()

		v, err := r.board(t.Context())
		if err != nil || v.Enabled || v.OffReason != OffStopped {
			t.Errorf("%s: the block %+v, %v", when, v, err)
		}

		if got := cli.changes(); len(got) != 0 {
			t.Errorf("%s: ran %v", when, got)
		}
	}

	cli.setBackend("Stopped")
	testkit.Eventually(t, "the entry off", func() bool { return r.View().State == StateOff && status(t, r.sec.Addr) == 0 })
	stoppedOff("stopped")

	cmds := commands(r)
	if _, err := cmds[CmdTailnetOn](t.Context(), ""); err != nil {
		t.Fatal(err)
	}

	stoppedOff("Turn on while stopped")

	if p, u := h.problem(problemServe), h.problem(problemUnserve); p != "" || u != "" {
		t.Errorf("problems %q, %q", p, u)
	}

	// The app quit: the CLI does not answer until it runs again.
	cli.answer("", errors.New("exit status 1"))

	before := cli.statusReads()

	testkit.Eventually(t, "serve asked again", func() bool { return cli.statusReads() > before+1 })

	cli.setBackend("Running")
	cli.answer(serveConfig("http://"+r.sec.Addr, ""), nil)
	testkit.Eventually(t, "the leftover serve removed", func() bool {
		return slices.Equal(cli.changes(), []string{"serve --https=443 off"})
	})

	if _, err := cmds[CmdTailnetOff](t.Context(), ""); err != nil {
		t.Fatal(err)
	}

	if v, err := r.board(t.Context()); err != nil || v.OffReason != "" {
		t.Errorf("after Turn off: reason %q, %v", v.OffReason, err)
	}
}

// pairAlice pairs alice's phone, answering its code and device token.
func pairAlice(t *testing.T, r *Remote) (code, token string) {
	t.Helper()

	ctx := t.Context()

	key, _, err := r.devices.Pair(ctx, sdkremote.TransportServe)
	if err != nil {
		t.Fatal(err)
	}

	first, err := r.devices.Claim(ctx, sdkremote.TransportServe, key, "alice@example.com", "100.88.3.44", "Phone")
	if err != nil {
		t.Fatal(err)
	}

	if err = r.devices.Approve(ctx, first.ID, first.Code); err != nil {
		t.Fatal(err)
	}

	token, _, err = r.devices.Poll(ctx, sdkremote.TransportServe, first.Pending)
	if err != nil {
		t.Fatal(err)
	}

	return first.Code, token
}

func TestDevicesRecordEventsWithoutStoreWrite(t *testing.T) {
	t.Parallel()

	ctx := t.Context()

	db, err := storetest.Open(t, &paths.Paths{DB: filepath.Join(t.TempDir(), "patrol.db")})
	if err != nil {
		t.Fatal(err)
	}

	var heard []error

	st := features.NewStore(Name, Row().Caps, func(table string) bool { return table == devices }, db, db,
		func(_ context.Context, err error) { heard = append(heard, err) })
	devs := sdkremote.SQLDevices(func() sdkremote.TxQuerier { return st.Write() }, func() store.Querier { return st.Read() })

	id, err := devs.Add(ctx, &sdkremote.Device{Kind: "desktop", Node: "loopback", Name: "Browser", Created: 1, LastSeen: 1}, "hash",
		&journal.Event{Kind: sdkremote.KindPaired, Actor: "patrol", Text: "paired a desktop browser"})
	if err != nil {
		t.Fatal(err)
	}

	if _, ok, err := devs.ByHash(ctx, "hash"); err != nil || !ok {
		t.Fatalf("device row: %v, %v", ok, err)
	}

	if done, err := devs.Revoke(ctx, id, 2, &journal.Event{Kind: sdkremote.KindForgot, Actor: "user", Text: "forgot"}); err != nil || !done {
		t.Fatalf("revoke: %v, %v", done, err)
	}

	if len(kinds(t, db, sdkremote.KindPaired)) != 1 || len(kinds(t, db, sdkremote.KindForgot)) != 1 || len(heard) != 0 {
		t.Errorf("events missing or capability refusals: %v", heard)
	}
}

// setPasskey keeps a new passkey on the one device id and answers it with the block, which must show it.
func setPasskey(t *testing.T, r *Remote, h *host, id int64) (*remotetest.Key, RemoteView) {
	t.Helper()

	key, st := remotetest.NewKey(t), h.Store(Name)
	devs := sdkremote.SQLDevices(func() sdkremote.TxQuerier { return st.Write() }, func() store.Querier { return st.Read() })

	if done, err := devs.SetPasskey(t.Context(), id, 0, key.ID, key.SPKI,
		&journal.Event{Kind: sdkremote.KindPasskey, Actor: "user", Text: "added a passkey"}); err != nil || !done {
		t.Fatalf("set passkey: %v, %v", done, err)
	}

	v, err := r.board(t.Context())
	if err != nil || !v.Devices[0].Passkey {
		t.Errorf("devices with a passkey %+v: %v", v.Devices, err)
	}

	return key, v
}

// wantServeView fails unless the view holds alice's phone and bob's claim, both through serve.
func wantServeView(t *testing.T, v *RemoteView) {
	t.Helper()

	const serve = string(sdkremote.TransportServe)

	if len(v.Devices) != 1 {
		t.Fatalf("devices %+v", v.Devices)
	}

	if d := v.Devices[0]; d.Login != "alice@example.com" || d.Node != "100.88.3.44" || d.Transport != serve || d.LastSeen == 0 ||
		d.Until != d.LastSeen+7*24*60*60 || d.Passkey {
		t.Errorf("device %+v", d)
	}

	if !v.Pairing.Open || v.Pairing.Transport != serve || v.Pairing.Claim == nil {
		t.Fatalf("pairing %+v", v.Pairing)
	}

	if c := v.Pairing.Claim; c.Login != "bob@example.com" || c.Node != "100.88.3.45" || c.Name != "Tablet" {
		t.Errorf("claim %+v", c)
	}
}

func TestViewListsDevices(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r, h, _ := newRemote(t, testHost)
	code, token := pairAlice(t, r)

	key, _, err := r.devices.Pair(ctx, sdkremote.TransportServe)
	if err != nil {
		t.Fatal(err)
	}

	claim, err := r.devices.Claim(ctx, sdkremote.TransportServe, key, "bob@example.com", "100.88.3.45", "Tablet")
	if err != nil {
		t.Fatal(err)
	}

	v, err := r.board(ctx)
	if err != nil {
		t.Fatal(err)
	}

	wantServeView(t, &v)

	passkey, v := setPasskey(t, r, h, v.Devices[0].ID)

	var hash string
	if err = h.db.QueryRowContext(ctx, `SELECT token_hash FROM remote_devices`).Scan(&hash); err != nil {
		t.Fatal(err)
	}

	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}

	for _, secret := range []string{key, claim.Code, claim.Pending, code, token, hash,
		base64.StdEncoding.EncodeToString(passkey.ID), base64.StdEncoding.EncodeToString(passkey.SPKI)} {
		if strings.Contains(string(b), secret) {
			t.Errorf("the block holds a secret: %s", b)
		}
	}

	if len(kinds(t, h.db, sdkremote.KindPaired)) != 1 || len(kinds(t, h.db, sdkremote.KindClaim)) != 2 {
		t.Error("pairing events missing")
	}
}

func TestPushMarksPassTheCheck(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	_, h, _ := newRemote(t, testHost)

	for _, id := range []int{1, 2} {
		if _, err := h.db.ExecContext(ctx, `INSERT INTO delivery (id, at, channel, recipient, sender, body, transport)
			VALUES (?, 1, 'note', 'user', 'keeper', 'text', 'delivered')`, id); err != nil {
			t.Fatal(err)
		}
	}

	var heard []error

	st := features.NewStore(Name, Row().Caps, func(table string) bool { return slices.Contains(Declaration().Keeps.Tables, table) }, h.db, h.db,
		func(_ context.Context, err error) { heard = append(heard, err) })
	pushes := sdkremote.SQLPush(func() sdkremote.TxQuerier { return st.Write() }, func() store.Querier { return st.Read() })

	marked := func(want ...int64) {
		t.Helper()

		got, err := pushes.Marked(ctx)
		slices.Sort(got)

		if err != nil || !slices.Equal(got, want) {
			t.Errorf("marked %v, %v, want %v", got, err, want)
		}
	}

	if err := pushes.Mark(ctx, []int64{1, 2}, 1); err != nil {
		t.Fatal(err)
	}

	marked(1, 2)

	if err := pushes.Unmark(ctx, []int64{1, 2}); err != nil {
		t.Fatal(err)
	}

	marked()

	if len(heard) != 0 {
		t.Errorf("capability refusals: %v", heard)
	}
}

func TestFeatureOffDropsPush(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	r, h, _ := newRemote(t, testHost)
	_, _ = pairAlice(t, r)

	var heard []error

	st := features.NewStore(Name, Row().Caps, func(table string) bool { return slices.Contains(Declaration().Keeps.Tables, table) }, h.db, h.db,
		func(_ context.Context, err error) { heard = append(heard, err) })
	pushes := sdkremote.SQLPush(func() sdkremote.TxQuerier { return st.Write() }, func() store.Querier { return st.Read() })

	if _, err := pushes.Key(ctx); err != nil {
		t.Fatal(err)
	}

	if done, err := pushes.Save(ctx, 1, &remote.PushSubscription{Endpoint: "https://web.push.apple.com/x", P256dh: []byte{4}, Auth: []byte{1}},
		&journal.Event{Kind: sdkremote.KindPush, Actor: "user", Text: "turned on"}); err != nil || !done {
		t.Fatalf("save: %v, %v", done, err)
	}

	subscribed := func(when string, want bool) {
		t.Helper()

		if v, err := r.board(ctx); err != nil || len(v.Devices) != 1 || v.Devices[0].Push != want {
			t.Errorf("%s: devices %+v, %v, want push %v", when, v.Devices, err, want)
		}
	}

	subscribed("saved", true)

	if err := r.devices.SendTest(ctx, 1, sdkremote.ServeTransport(testHost)); !errors.Is(err, remote.ErrPushOff) {
		t.Errorf("a test while the entry is not running: %v", err)
	}

	for _, kind := range []string{kindOn, kindOff} {
		subs := r.Module().Subscriptions

		i := slices.IndexFunc(subs, func(s sdk.Subscription) bool { return s.Kind == kind })

		if err := st.Write().Tx(ctx, func(ctx context.Context, tx store.Querier) error {
			return subs[i].Run(ctx, tx, &journal.Event{Kind: kind})
		}); err != nil {
			t.Fatal(err)
		}

		subscribed(kind, kind == kindOn)
	}

	if len(heard) != 0 {
		t.Errorf("capability refusals: %v", heard)
	}
}
