package app

import (
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	kindfeature "patrol/features/kind"
	"patrol/internal/config"
	"patrol/internal/devkube"
	"patrol/internal/proposal"
	"patrol/internal/repotest"
	"patrol/internal/session"
	"patrol/internal/web"
)

// nk is the page's key of a value, written as the old sections named it.
func nk(old string) string {
	for _, r := range [][2]string{
		{"kube.", "rollouts.kube."}, {"release.", "rollouts.release."}, {"jobs.jira.", "jira.jobs.jira."}, {"jobs.mrs.", "gitlab.jobs.mrs."},
		{"jobs.web.", "page.jobs.web."}, {"jobs.rollouts.", "rollouts.jobs.rollouts."}, {"agents.", "team.agents."},
		{"leaders.foreman.slots", "tasks.slots"}, {"leaders.inspector.stale_after", "reviews.stale_after"},
		{"flow.issues.", "issues.limits."}, {"profiles.", "claude.profiles."}, {"languages.", "app.languages."},
		{"tuning.step_log_keep", "team.step_log_keep"}, {"tuning.disk_classes", "store.disk_classes"}, {"sandbox.", "security.sandbox."},
		{"team.", "gitlab."}, {"devkube.", "kind.devkube."}, {"repositories.a.", "repositories.repos.a."}, {"experts.", "team.experts."},
		{"worktree.", "repositories.worktree."}, {"gate.", "security.gate."}, {"paths.", "app.paths."}, {"checks.vpn.", "app.checks.vpn."},
		{"checks.docker.", "docker.checks.docker."}, {"checks.internet.", "net.checks.internet."}, {"checks.claude.", "claude.checks.claude."},
		{"checks.unlocked.", "os.checks.unlocked."}, {"checks.work-net.", "work-net.checks.work-net."}, {"ui.", "page."}, {"features.", ""},
	} {
		if rest, ok := strings.CutPrefix(old, r[0]); ok {
			if r[0] == "features." {
				return rest
			}

			return r[1] + rest
		}
	}

	return old
}

func TestView(t *testing.T) {
	t.Parallel()

	data := "rollouts:\n  kube:\n    clusters:\n      s0: {env: stage}\n      kind-dev: {env: stage}\n    workload: {container: web}\n" +
		"app:\n  checks:\n    vpn: {type: cmd, run: [x], before: [poll], on_fail: stop}\n" +
		"docker:\n  checks:\n    docker: {type: cmd, run: [x], every: 1m}\n    kind: {type: cmd, run: [x], every: 1m}\n" +
		"  start: [vm, start]\n  stop: [vm, stop]\nkind: {}\n" +
		"issues: {needs: [net], live: [internet], parallel: 4}\n" +
		"jira: {jobs: {jira: {every: 20m}}}\n" +
		"team: {agents: {guard: {jobs: {security: {every: 12h}}}}}\n" +
		"claude:\n  profiles:\n    work: {config_dir: /w}\n" +
		"repositories:\n  repos:\n    a: {docker: {without: true}, make: {targets: [check]}}\n"

	y, err := config.Bytes([]byte(data))
	if err != nil {
		t.Fatal(err)
	}

	sh, err := readShared(y, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	s, err := readSections(y)
	if err != nil {
		t.Fatal(err)
	}

	v := View("config.yml", y.Data, effective(sh, s), routes(s.profiles, s.patrol.WorkAgents()))
	rows := viewRows(v)

	for key, want := range map[string]string{
		"kube.clusters.s0.env":             "*stage",
		"kube.clusters.s0.namespaces":      " []",
		"kube.workload.container":          "*web",
		"kube.workload.service_label":      " app",
		"kube.envs.prod":                   " prod",
		"features.issues.live":             "*[internet]",
		"features.tasks.needs":             " [claude, jira, gitlab, rollouts, store]",
		"features.page.what":               " The page: served and pushed to the browser",
		"checks.vpn.run":                   "*[x]",
		"checks.vpn.timeout":               " 20s",
		"checks.internet.target":           " api.anthropic.com:443",
		"checks.docker.every":              "*1m",
		"checks.docker.timeout":            " 5s",
		"checks.claude.every":              " 5m",
		"jobs.jira.every":                  "*20m",
		"jobs.jira.timeout":                " 1m30s",
		"jobs.jira.owner":                  " patrol",
		"jobs.mrs.busy":                    " 1m",
		"jobs.web.owner":                   " patrol",
		"issues.parallel":                  "*4",
		"agents.steward.deep":              " 72h",
		"leaders.foreman.slots":            " 4",
		"leaders.inspector.stale_after":    " 72h",
		"agents.guard.jobs.security.every": "*12h",
		"agents.keeper.jobs.cards.every":   " 24h",
		"agents.guard.subscriptions":       " true",
		"agents.designer.deep":             " 336h",
		"flow.issues.design_rounds":        " 2",
		"flow.issues.rounds_steward":       " 3",
		"flow.issues.rounds_user":          " 6",
		"profiles.work.config_dir":         "*/w",
		"profiles.patrol.config_dir":       " ",
		"languages.user_guide.all":         " ",
		"languages.user_guide.patrol":      " ",
		"languages.user_guide.work":        " ",
		"release.rollout.checks.tag":       " [0m, 30m]",
		"agents.coder.ceiling.model":       " opus",
		"jira.token_cmd":                   " []",
		"sessions.context_save":            " 60",
		"tuning.step_log_keep":             " 168h",
		"tuning.disk_classes[0].name":      " item-logs",
		"tuning.disk_classes[0].globs":     ` ['shared/items/[0-9]*/steps']`,
		"tuning.disk_classes[0].budget":    " 3G",
		"tuning.disk_classes[0].owner":     " step runner",
		"tuning.disk_classes[3].retention": " 24h",
		"sandbox.pins":                     " {}",
		"plugins.marketplaces":             " []",
		"team.developers":                  " []",
		"team.reviewers":                   " []",
		"devkube.ports.first":              " 18080",
		"docker.start":                     "*[vm, start]",
		"docker.status":                    " [docker, info, --format, '{{.ServerVersion}}']",
		"docker.idle":                      " 30m",
		"docker.start_wait":                " 3m",
		"docker.retry":                     " 5m",
		"repositories.a.docker.without":    "*true",
		"repositories.a.make.targets":      "*[check]",
		"kind.cluster":                     " dev",
		"experts.timeout":                  " 8m",
		"languages.team":                   " English",
		"worktree.copy":                    " [.env, vendor, .npmrc]",
		"gate.protected":                   " [.gitlab-ci.yml]",
		"gitlab.host":                      " gitlab.com",
		"paths.db":                         " .run/patrol.db",
	} {
		if got, ok := rows[nk(key)]; !ok || got != want {
			t.Errorf("%s = %q, want %q", nk(key), got, want)
		}
	}

	if _, ok := rows[nk("agents.editor.floor.model")]; ok {
		t.Error("an unbounded agent shows an empty floor")
	}

	checkJobRows(t, rows)

	checkRoutes(t, v)
}

// checkJobRows: no row for a job's busy or quiet it ignores, nor for a pace of a loop.
func checkJobRows(t *testing.T, rows map[string]string) {
	t.Helper()

	for key := range rows {
		if strings.Contains(key, ".jobs.jira.") && !strings.HasSuffix(key, ".every") && !strings.HasSuffix(key, ".timeout") &&
			!strings.HasSuffix(key, ".owner") || strings.Contains(key, ".jobs.web.") && !strings.HasSuffix(key, ".owner") {
			t.Errorf("row %s is shown", key)
		}
	}
}

func TestViewKindSection(t *testing.T) {
	t.Parallel()

	const tail = "docker:\n  start: [vm, start]\n  stop: [vm, stop]\nrepositories:\n  repos:\n    a: {docker: {without: true}}\n"

	for data, want := range map[string]map[string]string{
		"kind: {cluster: own, system_namespaces: [kube-system]}\n" + tail: {
			"kind.cluster": "*own", "kind.system_namespaces": "*[kube-system]",
		},
		tail: {"kind.cluster": " "},
	} {
		y, err := config.Bytes([]byte(data))
		if err != nil {
			t.Fatal(err)
		}

		sh, err := readShared(y, io.Discard)
		if err != nil {
			t.Fatal(err)
		}

		s, err := readSections(y)
		if err != nil {
			t.Fatal(err)
		}

		rows := viewRows(View("config.yml", y.Data, effective(sh, s), nil))
		want["docker.start"], want["repositories.a.docker.without"], want["ui.addr"] = "*[vm, start]", "*true", " 127.0.0.1:7307"

		for key, value := range want {
			if rows[nk(key)] != value {
				t.Errorf("%q: %s = %q, want %q", data, nk(key), rows[nk(key)], value)
			}
		}
	}
}

// viewRows are v's values by section and key, a set value marked *.
func defaultRow(t *testing.T, section, key string) string {
	t.Helper()

	d, err := defaultView()
	if err != nil {
		t.Fatal(err)
	}

	for _, sec := range d.Sections {
		for _, r := range sec.Rows {
			if sec.Name+"."+r.Key == nk(section+"."+key) {
				return r.Value
			}
		}
	}

	t.Fatalf("no default row %s.%s", section, key)

	return ""
}

func TestViewDefaultsEmptyConfig(t *testing.T) {
	t.Parallel()

	d, err := defaultView()
	if err != nil {
		t.Fatal(err)
	}

	if len(d.Sections) < len(defaultFeatures(t))/2 {
		t.Errorf("%d sections for %d features", len(d.Sections), len(defaultFeatures(t)))
	}

	for _, sec := range d.Sections {
		for _, r := range sec.Rows {
			if r.Set || r.Default {
				t.Errorf("%s.%s marked in an empty document", sec.Name, r.Key)
			}
		}
	}
}

func warningsOf(t *testing.T, data string) []string {
	t.Helper()

	y, err := config.Bytes([]byte(data))
	if err != nil {
		t.Fatal(err)
	}

	w, err := Warnings(y)
	if err != nil {
		t.Fatal(err)
	}

	return w
}

func TestViewMarksDefault(t *testing.T) {
	t.Parallel()

	effort := defaultRow(t, "agents", "architect.effort")
	data := "team:\n  agents:\n    architect: {effort: " + effort + "}\n    reviewer: {effort: nope-" + effort + "}\n" +
		"app:\n  checks:\n    vpn: {type: cmd, run: [x], before: [poll], on_fail: stop}\n"

	y, err := config.Bytes([]byte(data))
	if err != nil {
		t.Skip(err)
	}

	sh, err := readShared(y, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	s, err := readSections(y)
	if err != nil {
		t.Fatal(err)
	}

	v := View("config.yml", y.Data, effective(sh, s), nil)
	d, _ := defaultView()
	markDefaults(v, d)

	var got []string

	for _, sec := range v.Sections {
		for _, r := range sec.Rows {
			if r.Default {
				got = append(got, sec.Name+"."+r.Key)
			}
		}
	}

	if !slices.Contains(got, "team.agents.architect.effort") {
		t.Errorf("team.agents.architect.effort not Default: %v", got)
	}

	for _, k := range got {
		if strings.HasPrefix(k, "app.checks.vpn.") || k == "team.agents.reviewer.effort" {
			t.Errorf("%s is Default", k)
		}
	}

	checkBuiltin(t, v)
}

func checkBuiltin(t *testing.T, v *web.ConfigView) {
	t.Helper()

	for _, sec := range v.Sections {
		for _, r := range sec.Rows {
			switch {
			case sec.Name == "team" && r.Key == "agents.reviewer.effort":
				if r.Builtin == "" || r.Builtin == r.Value {
					t.Errorf("reviewer.effort Builtin %q", r.Builtin)
				}
			case r.Builtin != "" && (!r.Set || r.Default):
				t.Errorf("%s.%s has Builtin %q", sec.Name, r.Key, r.Builtin)
			}
		}
	}
}

// needRows are the features rows of config.example.yml that bind each gate to its folder's profile.
const needRows = "issues: {needs: [claude/patrol]}\ntasks: {needs: [claude/work]}\nreviews: {needs: [claude/work]}\n"

func TestWarningsProfileNeeds(t *testing.T) {
	t.Parallel()

	if w := warningsOf(t, needRows); len(w) != 0 {
		t.Errorf("matching rows warn: %v", w)
	}

	effort := defaultRow(t, "agents", "architect.effort")
	if w := warningsOf(t, needRows+"team:\n  agents:\n    architect: {effort: "+effort+"}\n"); len(w) != 0 {
		t.Errorf("a value equal to its default warns: %v", w)
	}

	w := warningsOf(t, needRows+"claude:\n  folders:\n    - {path: ., name: x, profile: work}\n")
	want := "warning: issues.needs lacks claude/work: its folder runs on work"

	if len(w) != 1 || w[0] != want {
		t.Errorf("warnings %v, want [%s]", w, want)
	}

	if w := warningsOf(t, "tasks: {needs: [claude/work]}\nreviews: {needs: [claude/work]}\n"); len(w) != 1 ||
		!strings.Contains(w[0], "issues.needs lacks claude/patrol") {
		t.Errorf("a missing issues row: %v", w)
	}
}

func viewRows(v *web.ConfigView) map[string]string {
	rows := map[string]string{}

	for _, sec := range v.Sections {
		for _, r := range sec.Rows {
			mark := " "
			if r.Set {
				mark = "*"
			}

			rows[sec.Name+"."+r.Key] = mark + r.Value
		}
	}

	return rows
}

func checkRoutes(t *testing.T, v *web.ConfigView) {
	t.Helper()

	if len(v.Sections) < len(defaultFeatures(t))/2 {
		t.Errorf("%d sections for %d features", len(v.Sections), len(defaultFeatures(t)))
	}

	for _, r := range v.Routes {
		if strings.HasPrefix(r.Sessions, "part") && (r.Profile != session.RouteWork || r.Dir != "/w") {
			t.Errorf("part steps route %+v", r)
		}

		if strings.HasPrefix(r.Sessions, "area runs of") && r.Sessions != "area runs of foreman, inspector" {
			t.Errorf("work areas %q", r.Sessions)
		}
	}
}

// TestSeededView: the seeded config.yml, the example commented out, sets no key, so the page marks none as set.
func TestSeededView(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(repotest.Path(config.ExampleName))
	if err != nil {
		t.Fatal(err)
	}

	seeded := viewOf(t, string(config.Commented(data)))
	empty := viewOf(t, "")

	if len(seeded.Sections) != len(empty.Sections) {
		t.Fatalf("%d sections, want %d", len(seeded.Sections), len(empty.Sections))
	}

	for i, sec := range seeded.Sections {
		for j, r := range sec.Rows {
			if r.Set || r != empty.Sections[i].Rows[j] {
				t.Errorf("%s.%s: seeded %+v, empty %+v", sec.Name, r.Key, r, empty.Sections[i].Rows[j])
			}
		}
	}

	for _, r := range seeded.Sections[slices.IndexFunc(seeded.Sections, func(s web.ConfigSection) bool { return s.Name == "repositories" })].Rows {
		if r.Key == "worktree.copy" && !strings.Contains(r.Doc, ".worktreeinclude") {
			t.Errorf("worktree.copy doc %q", r.Doc)
		}
	}
}

func viewOf(t *testing.T, data string) *web.ConfigView {
	t.Helper()

	y, err := config.Bytes([]byte(data))
	if err != nil {
		t.Fatal(err)
	}

	sh, err := readShared(y, io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	s, err := readSections(y)
	if err != nil {
		t.Fatal(err)
	}

	return View("config.yml", y.Data, effective(sh, s), nil)
}

func TestViewRedactsSecrets(t *testing.T) {
	t.Parallel()

	secrets := []string{"s3cr3t-hmac-key", "h3ad3r-api-key", "h3ad3r-tenant"}

	v := viewOf(t, "kind: {devkube: {sign: {header: X-Sign, secret: "+secrets[0]+"}, tools_auth: {headers: ['X-Api: "+
		secrets[1]+"', 'X-Tenant: "+secrets[2]+"']}}}\n")
	for _, key := range []string{"kind.devkube.sign.secret", "kind.devkube.tools_auth.headers"} {
		if got := viewRows(v)[key]; got != "*<redacted>" {
			t.Errorf("set %s shows %q", key, got)
		}
	}

	for _, sec := range v.Sections {
		for _, r := range sec.Rows {
			for _, secret := range secrets {
				if strings.Contains(r.Value+r.Builtin+r.Doc, secret) {
					t.Errorf("%s.%s holds a secret", sec.Name, r.Key)
				}
			}
		}
	}

	// A config refuses a header without a secret, so the empty row needs the value itself.
	sec := kindfeature.DefaultSection()
	sec.Devkube = devkube.Config{Sign: devkube.Sign{Header: "X-Sign"}}

	if got, ok := viewRows(View("", nil, map[string]any{"kind": sec}, nil))["kind.devkube.sign.secret"]; !ok || got != " " {
		t.Errorf("empty secret shows %q, row %v", got, ok)
	}
}

func TestViewProfileRows(t *testing.T) {
	t.Parallel()

	v := viewOf(t, "claude: {profiles: {extra: {config_dir: /e}}}\napp: {languages: {user_guide: {extra: local/e.md}}}\n")
	rows := viewRows(v)
	docs := map[string]string{}

	for _, sec := range v.Sections {
		for _, r := range sec.Rows {
			docs[sec.Name+"."+r.Key] = r.Doc
		}
	}

	for key, want := range map[string]string{
		"claude.profiles.patrol.config_dir": " ",
		"claude.profiles.work.config_dir":   " ",
		"claude.profiles.extra.config_dir":  "*/e",
		"app.languages.user_guide.all":      " ",
		"app.languages.user_guide.patrol":   " ",
		"app.languages.user_guide.work":     " ",
		"app.languages.user_guide.extra":    "*local/e.md",
	} {
		if got, ok := rows[key]; !ok || got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}

		if docs[key] == "" {
			t.Errorf("%s has no doc", key)
		}
	}

	if got := docs["app.languages.user_guide.patrol"]; got != guideDoc("patrol") {
		t.Errorf("user_guide.patrol doc %q", got)
	}
}

// The leaders' limits show under the features that lead: the config page reads them from agentRows (view.go).
func TestViewLeaderLimitsByFeature(t *testing.T) {
	t.Parallel()

	rows := viewRows(viewOf(t, "issues: {parallel: 7}\n"+
		"tasks: {slots: 3, part_parallel: 5, stuck_after: 2h, steps: {test: {parallel: 1}}}\n"+
		"reviews: {slots: 1, stale_after: 24h, steps: {review: {parallel: 2}}}\n"))

	for key, want := range map[string]string{
		"issues.parallel": "*7", "tasks.slots": "*3", "tasks.part_parallel": "*5", "tasks.stuck_after": "*2h",
		"reviews.slots": "*1", "reviews.stale_after": "*24h",
		"tasks.steps.test.parallel": "*1", "reviews.steps.review.parallel": "*2",
	} {
		if rows[key] != want {
			t.Errorf("%s = %q, want %q", key, rows[key], want)
		}
	}

	for key := range rows {
		for _, moved := range []string{"steward.parallel", "foreman.slots", "foreman.part_parallel", "foreman.stuck_after", "inspector.slots", "inspector.stale_after"} {
			if !strings.HasSuffix(key, "agents."+moved) {
				continue
			}

			t.Errorf("row %s is shown under agents", key)
		}
	}
}

func TestLiveKeys(t *testing.T) {
	t.Parallel()

	man, err := NewManifest()
	if err != nil {
		t.Fatal(err)
	}

	for key, want := range map[string]bool{
		"issues.parallel": true, "issues.steps": true, "issues.steps.code": true, "issues.steps.code.parallel": true,
		"issues.steps.checks.cpus": true, "issues.steps.checks.commands": true, "issues.steps.checks.memory": true,
		"tasks.part_parallel": true, "tasks.steps": true, "tasks.steps.test.parallel": true,
		"reviews.slots": true, "reviews.steps.review.parallel": true,
		"issues.budget": false, "issues.steps.land.batch": false, "issues.steps.groom.slot": false, "issues.levels": false,
		"tasks.slots": false, "tasks.stuck_after": false, "reviews.stale_after": false, "team.area_parallel": false,
		"issues.nope": false, "nope.parallel": false,
	} {
		section, name, _ := strings.Cut(key, ".")
		if got := man.Live(section, name); got != want {
			t.Errorf("%s live %v, want %v", key, got, want)
		}
	}

	loaded := viewOf(t, "issues: {parallel: 3, budget: 50}\ntasks: {steps: {plan: {parallel: 1}}}\n")
	disk := viewOf(t, "issues: {parallel: 7, budget: 60}\ntasks: {steps: {code: {parallel: 2}, test: {parallel: 4}}}\n")
	rows := viewRows(liveView(loaded, disk, man.Live))

	for key, want := range map[string]string{
		"issues.parallel": "*7", "issues.budget": "*50", "tasks.steps.plan.parallel": "",
		"tasks.steps.code.parallel": "*2", "tasks.steps.test.parallel": "*4",
	} {
		if rows[key] != want {
			t.Errorf("%s = %q, want %q", key, rows[key], want)
		}
	}

	if got := viewRows(loaded)["issues.parallel"]; got != "*3" {
		t.Errorf("the loaded view changed: issues.parallel %q", got)
	}

	y := &config.YAML{Data: []byte("issues: {parallel: 7}\n"), Strict: true}

	marked, err := ConfigViewOf(y)
	if err != nil {
		t.Fatal(err)
	}

	edits := map[string]string{}

	for _, sec := range marked.Sections {
		for _, r := range sec.Rows {
			if edits[sec.Name+"."+r.Key] = r.Edit; r.Edit != "" && (sec.Name == "security" || sec.Name == "remote") {
				t.Errorf("%s.%s is editable", sec.Name, r.Key)
			}
		}
	}

	if edits["issues.parallel"] != "int" || edits["issues.steps.checks.parallel"] != "int" || edits["issues.steps.groom.slot"] != "" ||
		edits["tasks.slots"] != "" {
		t.Errorf("edit kinds %v", edits)
	}

	if want := proposal.Sum(y.Data); marked.Hash != want || liveView(loaded, marked, man.Live).Hash != want {
		t.Errorf("hash %q, want the file's %q in both views", marked.Hash, want)
	}
}

func TestViewIssueSlots(t *testing.T) {
	t.Parallel()

	for data, want := range map[string]web.ConfigRow{
		"issues: {budget: 50}\n":  {Value: "4"},
		"issues: {parallel: 0}\n": {Value: "4", Set: true, Default: true},
		"issues: {parallel: 7}\n": {Value: "7", Set: true, Builtin: "4"},
	} {
		v, err := ConfigViewOf(&config.YAML{Data: []byte(data), Strict: true})
		if err != nil {
			t.Fatal(err)
		}

		var got web.ConfigRow

		for _, sec := range v.Sections {
			for _, r := range sec.Rows {
				if sec.Name == "issues" && r.Key == "parallel" {
					got = web.ConfigRow{Value: r.Value, Set: r.Set, Default: r.Default, Builtin: r.Builtin}
				}
			}
		}

		if got != want {
			t.Errorf("%q: issues.parallel %+v, want %+v", data, got, want)
		}
	}
}

func TestViewLocalFeatureRows(t *testing.T) {
	t.Parallel()

	rows := viewRows(viewOf(t, "dots: {enable: true, dir: ~/d}\n"))

	for key, want := range map[string]string{"dots.enable": "*true", "dots.dir": "*~/d"} {
		if rows[key] != want {
			t.Errorf("%s = %q, want %q", key, rows[key], want)
		}
	}

	if _, ok := rows["dots.path"]; ok {
		t.Error("the path of a local feature without one is shown")
	}

	if got := viewRows(viewOf(t, "dots: {enable: true, path: ~/d}\n"))["dots.path"]; got != "*~/d" {
		t.Errorf("dots.path = %q, want the one set", got)
	}
}

func TestViewRoutesFollowFolders(t *testing.T) {
	t.Parallel()

	y, err := config.Bytes([]byte("claude:\n  profiles:\n    extra: {config_dir: /x}\n  folders:\n    - {path: ., name: root, profile: extra}\n"))
	if err != nil {
		t.Fatal(err)
	}

	s, err := readSections(y)
	if err != nil {
		t.Fatal(err)
	}

	s.profiles.Root, s.profiles.Repos = t.TempDir(), t.TempDir()

	got := map[string]string{}
	for _, r := range routes(s.profiles, s.patrol.WorkAgents()) {
		got[r.Sessions] = r.Profile
	}

	if got["issue steps and every other area run"] != "extra" || got["part and review steps"] != session.RouteWork {
		t.Errorf("routes %v, want the root's folder profile on the issue steps and work on the part steps", got)
	}

	rows := viewRows(viewOf(t, "claude: {profiles: {extra: {config_dir: /x}}}\n"))
	if _, ok := rows["app.languages.user_guide.extra"]; !ok {
		t.Error("a third profile has no user guide row")
	}
}
