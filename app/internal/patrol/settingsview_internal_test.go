package patrol

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"patrol/internal/features"
	"patrol/internal/localfeatures"
	"patrol/internal/paths"
	"patrol/internal/web"
)

func TestSettingsViewMarksPending(t *testing.T) {
	t.Parallel()

	w, _ := newConfigWatch(t)
	at := time.Now().Truncate(time.Second)

	w.edit(limitsDoc, at)

	stored, err := w.fileView()
	noErrT(t, err)
	w.startLive()

	pending := func(v *web.ConfigView) []string {
		var out []string

		for _, sec := range v.Sections {
			for _, r := range sec.Rows {
				if r.Pending {
					out = append(out, sec.Name+"."+r.Key)
				}
			}
		}

		return out
	}

	w.edit(strings.NewReplacer("parallel: 11", "parallel: 9", "slots: 17", "slots: 9").Replace(limitsDoc), at.Add(time.Minute))
	w.run()

	got := w.p.settingsView(t.Context(), *stored)
	if keys := pending(&got); !slices.Equal(keys, []string{"tasks.slots"}) {
		t.Errorf("pending %v, want tasks.slots alone: issues.parallel is live", keys)
	}

	if keys := pending(stored); len(keys) > 0 {
		t.Errorf("the stored view is marked: %v", keys)
	}

	tasks := func(v *web.ConfigView) *web.ConfigSection {
		return &v.Sections[slices.IndexFunc(v.Sections, func(s web.ConfigSection) bool { return s.Name == "tasks" })]
	}
	slots := func(v *web.ConfigView) web.ConfigRow {
		rows := tasks(v).Rows

		return rows[slices.IndexFunc(rows, func(r web.ConfigRow) bool { return r.Key == "slots" })]
	}

	if r := slots(&got); r.Value != "9" || r.Running != "17" || slots(stored).Value != "17" {
		t.Errorf("row %+v, want the file's 9 beside 17 in effect; stored %+v", r, slots(stored))
	}

	tasks(stored).Pieces = []web.ConfigPiece{{Key: "slots"}, {Key: "slot"}}

	got = w.p.settingsView(t.Context(), *stored)
	if p := tasks(&got).Pieces; !p[0].Pending || p[1].Pending || tasks(stored).Pieces[0].Pending {
		t.Errorf("pieces %+v, want the one that holds the waiting key pending", p)
	}

	tasks(stored).Pieces = nil

	w.edit(limitsDoc+"repositories: {repos: {acme/pictures: {docker: {without: true}}}}\n", at.Add(2*time.Minute))
	w.run()

	const added = "repos.acme/pictures.docker.without"

	got = w.p.settingsView(t.Context(), *stored)
	if keys := pending(&got); !slices.Equal(keys, []string{"repositories." + added}) {
		t.Errorf("pending %v, want the entry only the file has", keys)
	}

	if sec := got.Sections[len(got.Sections)-1]; sec.Name != "repositories" || len(sec.Rows) != 1 || sec.Rows[0].Value != "true" ||
		sec.Rows[0].Edit != "" {
		t.Errorf("the added section %+v, want the file's row without a form", sec)
	}

	if len(stored.Sections) != 3 {
		t.Errorf("the stored view has %d sections, want 3", len(stored.Sections))
	}

	w.edit(limitsDoc, at.Add(3*time.Minute))
	w.run()

	got = w.p.settingsView(t.Context(), *stored)
	if keys := pending(&got); len(keys) > 0 || len(got.Sections) != 3 {
		t.Errorf("pending %v in %d sections after the edit was undone", keys, len(got.Sections))
	}
}

// modeSwitch is a local feature whose command sets its switch.
func modeSwitch() *localfeatures.Feature {
	mode := ""
	cmd := features.PageCommand("sample-mode", features.Enum("mode", "loud", "quiet"))
	cmd.Run = func(_ context.Context, arg string) (bool, error) {
		mode = arg

		return false, nil
	}

	return &localfeatures.Feature{Entry: features.Feature{What: "a sample"}, Module: features.Module{
		Commands: []features.Command{cmd},
		Switches: []features.Switch{{Key: "sample-mode", Doc: "how loud it is", Default: "quiet", Store: "sample.txt",
			Values: features.Choices("sample-mode", "mode", nil, "loud", "quiet"),
			IsSet:  func(context.Context) (bool, error) { return mode != "", nil }}},
		Links: []features.SettingLink{{Key: "sample-rules", Doc: "its rules", To: "#/patrol"}},
	}}
}

// wantLinks fails without the links of the sample and the reviews feature.
func wantLinks(t *testing.T, links []web.LinkRow) {
	t.Helper()

	if !slices.Contains(links, web.LinkRow{Feature: "sample", Key: "sample-rules", Doc: "its rules", To: "#/patrol"}) ||
		!slices.ContainsFunc(links, func(l web.LinkRow) bool { return l.Feature == "reviews" && l.To == "#/reviews#sq-rules" }) {
		t.Errorf("links %+v", links)
	}
}

func TestSettingsViewSwitches(t *testing.T) {
	t.Parallel()

	p, _ := sidebarErrorPatrol(t)
	ctx, run := t.Context(), t.TempDir()
	p.paths = &paths.Paths{Run: run}
	p.cfg.Features = DefaultFeatures(p.manifest)
	useOuter(p)

	reg, err := p.joinLocal(&localfeatures.Row{Enable: true, Name: "sample"}, modeSwitch(), features.Set{}, p.modules())
	noErrT(t, err)

	p.mods = reg

	// set are the keys of the switches that hold a choice, the rest in unset; an enable switch is FEATURE/enable.
	read := func() (set, unset []string) {
		t.Helper()

		v := p.settingsView(ctx, web.ConfigView{})

		for _, s := range v.Switches {
			key := s.Key
			if key == features.SwitchEnable {
				key = s.Feature + "/" + key
			}

			if s.Doc == "" || s.Store == "" || !s.Live || len(s.Values) == 0 {
				t.Errorf("incomplete switch %+v", s)
			}

			if s.Set {
				set = append(set, key)
			} else {
				unset = append(unset, key)
			}
		}

		wantLinks(t, v.Links)

		return set, unset
	}

	own := []string{"awake-mode", "deputy-level", "docker-power", "foreman-intake", "inspector-intake", "kind-power", "pins-fold",
		"pins-place", "remote-lan", "remote-tailnet", "reviews/enable", "sample-mode", "steward-intake", "text-size"}

	exec := func(query string) {
		t.Helper()

		_, xerr := p.db.ExecContext(ctx, query)
		noErrT(t, xerr)
	}

	exec(`INSERT INTO power (feature, needed_at) VALUES ('docker', 1), ('kind', 1)`)

	level := func() string {
		v := p.settingsView(ctx, web.ConfigView{})

		return v.Switches[slices.IndexFunc(v.Switches, func(s web.SwitchRow) bool { return s.Key == "deputy-level" })].Value
	}

	if got := level(); got != "" {
		t.Errorf("deputy level %q before any choice", got)
	}

	set, unset := read()
	if len(set) > 0 {
		t.Errorf("set %v before any choice", set)
	}

	for _, key := range append([]string{"sample/enable"}, own...) {
		if !slices.Contains(unset, key) {
			t.Errorf("no switch %s in %v", key, unset)
		}
	}

	if slices.Contains(unset, "page/enable") {
		t.Error("a core feature has an enable switch")
	}

	for _, query := range []string{
		`INSERT INTO intake (leader, "on", by, at) VALUES ('steward', 1, 'user', 1), ('foreman', 0, 'user', 1), ('inspector', 1, 'user', 1)`,
		`INSERT INTO deputy_level (id, level, by, at) VALUES (1, 0, 'user', 1)`,
		`UPDATE power SET by = 'user'`,
		`INSERT INTO awake_mode (id, mode) VALUES (1, 'system')`,
		`INSERT INTO pin_setting (key, value) VALUES ('place', 'bottom'), ('fold', 'static')`,
		`INSERT INTO text_size (id, size) VALUES (1, 'large')`,
		`INSERT INTO feature_off (feature, by, at) VALUES ('reviews', 'user', 1)`,
	} {
		exec(query)
	}

	noErrT(t, os.WriteFile(filepath.Join(run, "remote-tailnet-off"), nil, 0o600))
	noErrT(t, os.Mkdir(filepath.Join(run, "remote-lan"), 0o700))
	noErrT(t, os.WriteFile(filepath.Join(run, "remote-lan", "entry.json"), []byte(`{"interface": "en0", "gateway": "g", "mac": "m"}`), 0o600))

	cmd, _ := p.modules().Command("sample-mode")
	_, err = cmd.Run(ctx, "loud")
	noErrT(t, err)

	set, _ = read()
	slices.Sort(set)

	if !slices.Equal(set, own) {
		t.Errorf("set %v, want %v", set, own)
	}

	if got := level(); got != "off" {
		t.Errorf("deputy level %q after the user chose 0, want off", got)
	}

	if n := callProblems(p); n > 0 {
		t.Errorf("%d problems reading the switches", n)
	}

	noErrT(t, os.WriteFile(filepath.Join(run, "remote-lan", "entry.json"), []byte("{"), 0o600))

	if set, _ = read(); slices.Contains(set, "remote-lan") || callProblem(p, "setting:remote-lan") == nil {
		t.Errorf("an unreadable switch file: set %v, want remote-lan unset and a problem", set)
	}
}
