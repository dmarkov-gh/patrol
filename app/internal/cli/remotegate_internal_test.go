package cli

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"patrol/internal/app"
	"patrol/internal/config"
	"patrol/internal/gate"
	"patrol/internal/paths"
	"patrol/internal/remote"
	"patrol/internal/web"
)

func TestRemoteGate(t *testing.T) {
	t.Parallel()

	hosts, ports := remoteGate("phone-mac.example.ts.net", "127.0.0.1:7306")
	if !slices.Equal(hosts, []string{"phone-mac.example.ts.net", "phone-mac"}) || !slices.Equal(ports, []int{7306}) {
		t.Errorf("host set: %v %v", hosts, ports)
	}

	if hosts, ports := remoteGate("", "127.0.0.1:7306"); hosts != nil || ports != nil {
		t.Errorf("host empty: %v %v", hosts, ports)
	}

	dir := lanDirOf(t.TempDir())
	own := func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("192.168.1.20"), netip.MustParseAddr("fe80::1")}, nil
	}

	lan := func(name string, want ...string) {
		t.Helper()

		if hosts, ports, err := lanGate(dir, 7443, own); err != nil || !slices.Equal(hosts, want) || !slices.Equal(ports, []int{7443}) {
			t.Errorf("%s: %v %v, %v", name, hosts, ports, err)
		}
	}

	lan("no certificate", "192.168.1.20")

	if _, err := remote.LANMake(dir, "Mac-Studio.local", time.Now()); err != nil {
		t.Fatal(err)
	}

	lan("a certificate", "mac-studio.local", "mac-studio", "192.168.1.20")

	if err := os.WriteFile(filepath.Join(dir, "leaf.pem"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}

	lan("a broken certificate", "192.168.1.20")

	failed := errors.New("no interfaces")
	if _, _, err := lanGate(dir, 7443, func() ([]netip.Addr, error) { return nil, failed }); !errors.Is(err, failed) {
		t.Errorf("unreadable addresses: %v", err)
	}
}

// A browser eval is refused the ports and names of the entries for a phone, as the Bash gate is.
func TestJudgeEvalRemote(t *testing.T) {
	t.Parallel()

	srv, err := web.New(&web.Config{Addr: "127.0.0.1:7307"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	run := t.TempDir()
	if _, err = remote.LANMake(lanDirOf(run), "lan-mac.local", time.Now()); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name, conf string
		tailnet    bool
	}{
		{"remote on", "remote:\n  host: phone-mac.example.ts.net\n  addr: 127.0.0.1:7306\n  lan_port: 7444\n", true},
		{"no tailnet host", "remote:\n  addr: 127.0.0.1:7306\n  lan_port: 7444\n", false},
	} {
		a := &app.App{Base: &app.Base{}}
		a.Config, a.Web, a.Paths = &config.YAML{Data: []byte(c.conf)}, srv, &paths.Paths{Run: run}

		for code, denied := range map[string]bool{
			"page.goto('http://127.0.0.1:7306/patrol')":            c.tailnet,
			"page.goto('https://phone-mac.example.ts.net/patrol')": c.tailnet,
			"page.goto('http://phone-mac/patrol')":                 c.tailnet,
			"page.goto('https://lan-mac.local/patrol')":            true,
			"page.goto('https://lan-mac/patrol')":                  true,
			"page.goto('https://localhost:7444/patrol')":           true,
			"page.goto('https://example.com/patrol')":              false,
		} {
			if d := judgeEval(a, code, "coder", false); (d.Reason == gate.WebMsg) != denied {
				t.Errorf("%s: %q: %+v", c.name, code, d)
			}
		}
	}
}
