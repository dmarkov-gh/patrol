package patrol

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"patrol/internal/config"
	"patrol/internal/paths"
	"patrol/internal/proc"
	"patrol/internal/settingrows"
	"patrol/internal/tracker"
	"patrol/internal/web"
)

// buildShows is the view a build with the defaults of `section.key` shows of doc, whose keys are `section.key` too; a
// key the build lacks is refused.
func buildShows(defaults map[string]string, doc []byte) ([]byte, error) {
	var set map[string]map[string]any
	if err := yaml.Unmarshal(doc, &set); err != nil {
		return nil, err
	}

	rows := maps.Clone(defaults)

	for section, keys := range set {
		for key, v := range keys {
			full := section + "." + key
			if _, ok := defaults[full]; !ok {
				return nil, fmt.Errorf("%w %s", config.ErrUnknownKey, full)
			}

			if v != nil {
				rows[full] = fmt.Sprint(v)
			}
		}
	}

	view := &web.ConfigView{}

	for _, full := range slices.Sorted(maps.Keys(rows)) {
		section, key, _ := strings.Cut(full, ".")
		if n := len(view.Sections); n == 0 || view.Sections[n-1].Name != section {
			view.Sections = append(view.Sections, web.ConfigSection{Name: section})
		}

		sec := &view.Sections[len(view.Sections)-1]
		sec.Rows = append(sec.Rows, web.ConfigRow{Key: key, Value: rows[full]})
	}

	return json.Marshal(view)
}

func defaultReads() settingrows.SettingReads {
	return settingrows.SettingReads{
		View:   func([]byte) (*web.ConfigView, error) { return &web.ConfigView{}, nil },
		Secret: func(key string) bool { return key == "a.token" },
		Mask:   func(data []byte) ([]byte, error) { return data, nil },
	}
}

func defaultLines(changes []tracker.DefaultChange) []string {
	out := make([]string, 0, len(changes))

	for i := range changes {
		c := &changes[i]
		out = append(out, c.Feature+"."+c.Key+" "+c.Was+">"+c.Value)
	}

	return out
}

func TestChangedDefaults(t *testing.T) {
	t.Parallel()

	base := map[string]string{
		"a.stuck": "1h", "a.slots": "2", "a.on": "true", "a.list": "[x]", "a.cmd": "make", "a.mine": "1",
		"a.keep": "7d", "a.token": "", "a.what": "old", "a.icon": "x", "a.owner": "x", "a.jobs[0].name": "one",
		"a.jobs[0].every": "1m", "a.map.one": "1", "a.empty": "[]",
	}
	cand := maps.Clone(base)
	maps.Copy(cand, map[string]string{
		"a.stuck": "2h", "a.slots": "3", "a.on": "false", "a.list": "[x, y]", "a.cmd": "make all", "a.mine": "5",
		"a.token": "<redacted>", "a.what": "new", "a.icon": "y", "a.owner": "y", "a.fresh": "1", "b.fresh": "1",
		"a.jobs[0].name": "zero", "a.jobs[0].every": "9m", "a.jobs[1].name": "one", "a.jobs[1].every": "1m",
		"a.empty[0].name": "n",
	})
	delete(cand, "a.keep")
	delete(cand, "a.empty")

	p := &Patrol{paths: &paths.Paths{Root: t.TempDir()}}
	p.SetSettingReads(defaultReads())
	p.settings.By.Run = func(_ context.Context, bin string, doc []byte) ([]byte, error) {
		// An omitempty value at zero has no row, yet the build knows its key.
		if bin == "base" {
			return buildShows(base, doc)
		}

		if strings.Contains(string(doc), "keep:") {
			return []byte(`{}`), nil
		}

		return buildShows(cand, doc)
	}

	got, err := p.changedDefaults(t.Context(), "base", "cand", config.Origin{}, []byte("a:\n  mine: 4\n"))
	if err != nil {
		t.Fatal(err)
	}

	want := []string{
		"a.cmd make>make all", "a.empty []>[n]", "a.keep 7d>", "a.list [x]>[x, y]", "a.on true>false", "a.slots 2>3",
		"a.stuck 1h>2h", "a.token <redacted>><redacted>",
	}
	if lines := defaultLines(got); !slices.Equal(lines, want) {
		t.Errorf("changes %q, want %q", lines, want)
	}

	// With the real run, the candidate starts only as the origin it was given: the zero one runs nothing.
	p.settings.By.Run = nil
	dir := t.TempDir()
	base1, cand1 := filepath.Join(dir, "base"), filepath.Join(dir, "cand")

	for _, bin := range []string{base1, cand1} {
		noErr(t, os.WriteFile(bin, []byte("#!/bin/sh\n: >\"$0.ran\"\necho '{}'\n"), 0o755))
	}

	if _, err = p.changedDefaults(t.Context(), base1, cand1, config.Origin{}, nil); err == nil {
		t.Error("a candidate of unknown origin was read")
	}

	if ran, _ := filepath.Glob(filepath.Join(dir, "*.ran")); !slices.Equal(ran, []string{base1 + ".ran"}) {
		t.Errorf("ran %q, want the base alone", ran)
	}
}

func TestDefaultsBase(t *testing.T) {
	t.Parallel()

	repo, run, _ := buildRepo(t)
	run("branch", "-M", "main")

	source := filepath.Join(repo, appDir, "defaults")
	commit := func(value string) string {
		writeConfig(t, source, value)
		run("add", "-A")
		run("commit", "-q", "-m", value)

		return strings.TrimSpace(run("rev-parse", "HEAD"))
	}

	noErr(t, os.MkdirAll(filepath.Dir(source), 0o755))

	old := commit("1")
	commit("2")

	root := t.TempDir()
	noErr(t, os.MkdirAll(filepath.Join(root, "bin"), 0o755))
	writeConfig(t, filepath.Join(root, "bin", "patrol"), "1")

	p := &Patrol{paths: &paths.Paths{Root: root}}
	p.SetSettingReads(defaultReads())

	var (
		builds  int
		failure error
		running = old
	)

	// A build is a file holding the value its source has, which `config show` prints.
	p.gateBuild = func(_ context.Context, appDir, bin string) error {
		builds++

		if failure != nil {
			return failure
		}

		return os.Rename(filepath.Join(appDir, "defaults"), bin)
	}
	p.fileState = func(string) (string, bool, error) { return running, false, nil }
	p.settings.By.Run = func(_ context.Context, bin string, doc []byte) ([]byte, error) {
		data, err := os.ReadFile(bin)
		if err != nil {
			return nil, err
		}

		return buildShows(map[string]string{"a.n": string(data)}, doc)
	}

	compare := func(value string) (tracker.GateReplay, error) {
		cand := filepath.Join(root, "bin", "candidate")
		writeConfig(t, cand, value)

		var res tracker.GateReplay

		err := p.compareDefaults(t.Context(), repo, cand, config.Origin{}, &res)

		return res, err
	}

	for name, tc := range map[string]struct {
		value string
		want  []string
	}{
		"main's own change": {value: "2"},
		"a value put back":  {value: "1", want: []string{"a.n 2>1"}},
	} {
		got, err := compare(tc.value)
		if err != nil || got.DefaultsError != "" || !slices.Equal(defaultLines(got.Defaults), tc.want) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}

	if builds != 1 {
		t.Errorf("the base of one commit was built %d times", builds)
	}

	running = strings.TrimSpace(run("rev-parse", "HEAD"))

	if got, err := compare("2"); err != nil || !slices.Equal(defaultLines(got.Defaults), []string{"a.n 1>2"}) || builds != 1 {
		t.Errorf("bin/patrol of main's app/ is the base: %+v after %d builds, %v", got, builds, err)
	}

	running = old

	commit("3")

	failure = errors.New("boom: hush")

	if got, err := compare("3"); err != nil || got.DefaultsError != failBaseBuild || strings.Contains(got.DefaultsError, "hush") {
		t.Errorf("a failed base build: %+v, %v", got, err)
	}

	failure = proc.ErrStopped
	if _, err := compare("3"); !errors.Is(err, proc.ErrStopped) {
		t.Errorf("a stopped base build: %v", err)
	}
}
