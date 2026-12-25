package devkube

import (
	"errors"
	"slices"
	"testing"
)

func testHost() Host {
	return Host{
		Repo: "core", Image: "ui-stub:dev", Stub: []string{"Dockerfile", "conf/nginx.conf"}, StubDirs: []string{"build"},
		Builder: "node:20", Install: []string{"npm", "ci"}, Watch: []string{"npm", "run", "watch"},
		Env: []string{"NODE_ENV=development"}, Name: "ui-watch", Ready: "build/index.html",
		Sets: []string{"ui.image=ui-stub:dev", "ui.path={rel}/build"}, Service: "ui", Port: 80, Login: "dev@example.org",
	}
}

func TestHostValidate(t *testing.T) {
	t.Parallel()

	ok := testHost()
	if err := ok.Validate(); err != nil {
		t.Fatalf("the plain entry: %v", err)
	}

	for name, edit := range map[string]func(h *Host){
		"image":         func(h *Host) { h.Image = "UI stub" },
		"builder":       func(h *Host) { h.Builder = "-v/:/x" },
		"set":           func(h *Host) { h.Sets = []string{"a=b c"} },
		"set after rel": func(h *Host) { h.Sets = []string{"a={rel}$x"} },
		"repo":          func(h *Host) { h.Repo = "../core" },
		"absolute repo": func(h *Host) { h.Repo = "/core" },
		"ready":         func(h *Host) { h.Ready = "../index.html" },
		"stub":          func(h *Host) { h.Stub = []string{"../secret"} },
		"stub dir":      func(h *Host) { h.StubDirs = []string{"/etc"} },
		"name":          func(h *Host) { h.Name = "a b" },
		"env":           func(h *Host) { h.Env = []string{"A=$(id)"} },
		"install word":  func(h *Host) { h.Install = []string{"sh", "-c", "a;b"} },
		"no watch":      func(h *Host) { h.Watch = nil },
		"port":          func(h *Host) { h.Port = 0 },
		"login":         func(h *Host) { h.Login = "a b" },
	} {
		h := testHost()
		edit(&h)

		if err := h.Validate(); !errors.Is(err, ErrArg) {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}

	c := DefaultConfig()
	c.Hosts = map[string]Host{"../ui": ok}

	if err := c.Validate(); !errors.Is(err, ErrArg) {
		t.Errorf("a key outside REPOS: %v", err)
	}

	c.Hosts = map[string]Host{"grp/ui": ok}
	if err := c.Validate(); err != nil {
		t.Errorf("a valid entry: %v", err)
	}
}

func TestHostSetArgs(t *testing.T) {
	t.Parallel()

	h := testHost()

	got, err := h.SetArgs("grp/ui/.claude/worktrees/b")
	if err != nil {
		t.Fatal(err)
	}

	want := []string{"--set", "ui.image=ui-stub:dev", "--set", "ui.path=grp/ui/.claude/worktrees/b/build"}
	if !slices.Equal(got, want) {
		t.Errorf("SetArgs = %v, want %v", got, want)
	}

	if _, err = h.SetArgs("a b"); !errors.Is(err, ErrArg) {
		t.Errorf("a rel with a space: %v, want a refusal", err)
	}
}

func TestCheckMount(t *testing.T) {
	t.Parallel()

	if err := CheckMount("/repos/ui/wt"); err != nil {
		t.Errorf("a plain path: %v", err)
	}

	for _, w := range []string{"rel/wt", "/a:/b", "/a,b", "/a\nb"} {
		if err := CheckMount(w); !errors.Is(err, ErrArg) {
			t.Errorf("CheckMount(%q) = %v, want a refusal", w, err)
		}
	}
}

// A lease keeps the host worktree, whether patrol made it and the released UI's repo, in Take, Status and Holder.
func TestLeaseKeepsHost(t *testing.T) {
	t.Parallel()

	m, _ := leasesAt(t)
	c := claim("A-1", "core")
	c.Host, c.HostAdded, c.UI = "/repos/core/wt", true, "grp/ui"

	mustTake(t, m, c, live)

	list := mustStatus(t, m)
	if len(list) != 1 || list[0].Host != "/repos/core/wt" || !list[0].HostAdded || list[0].UI != "grp/ui" {
		t.Fatalf("status = %+v, want the host, its added mark and the UI repo", list)
	}

	h, err := m.Holder(t.Context(), "kind-dev", "core")
	if err != nil || h == nil || h.Host != "/repos/core/wt" || !h.HostAdded || h.UI != "grp/ui" {
		t.Fatalf("holder = %+v, %v", h, err)
	}
}

func TestLeasePlainHasNoHost(t *testing.T) {
	t.Parallel()

	m, _ := leasesAt(t)
	mustTake(t, m, claim("B-2", "other"), live)

	if h, _ := m.Holder(t.Context(), "kind-dev", "other"); h == nil || h.Host != "" || h.HostAdded {
		t.Fatalf("a plain lease = %+v, want no host", h)
	}
}
