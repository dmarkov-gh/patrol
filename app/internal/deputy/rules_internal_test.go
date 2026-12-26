package deputy

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"patrol/internal/flow"
	"patrol/internal/tracker"
)

const judgedTree = "t1"

// landOf is a passed land ask of the changed paths, each read as an edited text unless files names it.
func landOf(paths []string, files ...File) *Facts {
	f := &Facts{Item: tracker.KindIssue, Ask: flow.AskFinal, Action: tracker.ActLand, Size: tracker.SizeS, Tree: judgedTree,
		Passed: true, Changed: paths, Files: files}

	for _, p := range paths {
		if Reads(p) && fileOf(f, p) == nil {
			f.Files = append(f.Files, File{Path: p, Before: []byte("a\n"), After: []byte("b\n")})
		}
	}

	return f
}

func with(f *Facts, set func(*Facts)) *Facts {
	set(f)

	return f
}

func ask(kind, action string) *Facts {
	return &Facts{Item: tracker.KindIssue, Ask: kind, Action: action, Size: tracker.SizeS, Shots: true}
}

func addition(name, sql string) File {
	return File{Path: migrationsDir + name, After: []byte("-- +migrate Up\n" + sql), Added: true}
}

func TestDecide(t *testing.T) {
	t.Parallel()

	mode := addition("20990101000000_mode.sql", "ALTER TABLE item ADD COLUMN mode TEXT NOT NULL DEFAULT '';")
	ran := File{Path: "app/internal/patrol/reload_internal_test.go", After: []byte("if run.Exit != 3 || errors.As(err, &exec.ExitError{}) {")}

	args := File{Path: "app/internal/tracker/x.go", Before: []byte("package p\n"),
		After: []byte("package p\n\nvar args = os.Args[1:]\n")}

	for name, c := range map[string]struct {
		facts *Facts
		level int
		by    []string
	}{
		"a small groom's Go":             {ask(flow.AskGroom, tracker.ActApprove), 1, []string{Steward}},
		"a small groom's Rework":         {ask(flow.AskGroom, tracker.ActReply), 1, []string{Steward}},
		"a large groom":                  {with(ask(flow.AskGroom, tracker.ActApprove), func(f *Facts) { f.Size = tracker.SizeL }), 2, []string{Steward}},
		"a step's question":              {ask(AskQuestion, tracker.ActReply), 2, []string{Steward}},
		"a mockup":                       {ask(flow.AskMockup, tracker.ActApprove), 3, []string{Self}},
		"a mockup's Rework":              {ask(flow.AskMockup, tracker.ActReply), 3, []string{Self}},
		"the round cap":                  {ask(flow.AskCap, tracker.ActContinue), 3, []string{Sage}},
		"a stuck issue":                  {ask(AskStuck, tracker.ActReply), 3, []string{Sage}},
		"a plain land":                   {landOf([]string{"ui/src/a.ts", "docs/a.md"}), 1, nil},
		"a read of os.Args":              {landOf([]string{args.Path}, args), 1, nil},
		"a removed feature's land":       {with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Tap = []flow.Reason{{Kind: flow.ReasonRemoved}} }), 1, nil},
		"a reload's land":                {with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Tap = []flow.Reason{{Kind: flow.ReasonReload}} }), 1, nil},
		"scripts":                        {landOf([]string{"scripts/jobs/a/b.py"}), 2, []string{Guard}},
		"the store":                      {landOf([]string{"app/internal/store/store.go"}), 2, []string{Guard}},
		"the Makefile":                   {landOf([]string{"Makefile"}), 2, []string{Guard}},
		"a GNUmakefile":                  {landOf([]string{"GNUmakefile"}), 2, []string{Guard}},
		"the test runner's module":       {landOf([]string{"tools/go.mod"}), 2, []string{Guard}},
		"the TestMain helper":            {landOf([]string{"app/internal/repotest/repotest.go"}), 2, []string{Guard}},
		"the choice of checks":           {landOf([]string{"app/internal/issueflow/checks/checks.go"}), 2, []string{Guard}},
		"the worker brief":               {landOf([]string{tracker.WorkerBrief}), 2, []string{Guard}},
		"CLAUDE.md":                      {landOf([]string{"CLAUDE.md"}), 2, []string{Guard}},
		"a prompt":                       {landOf([]string{".claude/agents/coder.md"}), 2, []string{Guard}},
		"a migration":                    {landOf([]string{mode.Path}, mode), 2, []string{Guard}},
		"the flow":                       {landOf([]string{"app/internal/flow/state.go"}), 2, []string{Sage}},
		"scripts and the flow":           {landOf([]string{"scripts/a", "app/internal/flow/state.go"}), 2, []string{Guard, Sage}},
		"a guarded land's Rework":        {with(landOf([]string{"scripts/a"}), func(f *Facts) { f.Action = tracker.ActReply }), 2, []string{Guard}},
		"a disputed design":              {with(landOf([]string{"ui/src/a.ts"}), func(f *Facts) { f.Disputed = true }), 3, []string{Sage}},
		"a diff at both limits":          {with(landOf([]string{"ui/src/a.ts"}), func(f *Facts) { f.Big = Big(BigLines, BigFiles) }), 1, nil},
		"a line over":                    {with(landOf([]string{"ui/src/a.ts"}), func(f *Facts) { f.Big = Big(BigLines+1, 1) }), 2, []string{Sage}},
		"a file over":                    {with(landOf([]string{"ui/src/a.ts"}), func(f *Facts) { f.Big = Big(1, BigFiles+1) }), 2, []string{Sage}},
		"a test beside the pins":         {landOf([]string{"app/internal/patrol/x_internal_test.go"}), 1, nil},
		"a test that reads an exit code": {landOf([]string{ran.Path}, ran), 1, nil},
		"a step's prompt":                {landOf([]string{"app/internal/issueflow/prompt.go"}), 2, []string{Guard}},
		"the area checks":                {landOf([]string{"app/internal/area/check.go"}), 2, []string{Guard}},
		"the architecture doc":           {landOf([]string{"docs/Architecture.md"}), 2, []string{Guard}},
		"an instruction's states":        {landOf([]string{"app/internal/instruction/instruction.go"}), 2, []string{Guard}},
		"an instruction's readers":       {landOf([]string{"app/internal/instruction/target.go"}), 2, []string{Guard}},
		"an agent's own approval":        {with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Approvals = []tracker.Approval{{Bind: tracker.BindBeforeLand, By: Guard}} }), 1, nil},
		"the user's other approval":      {with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Approvals = []tracker.Approval{{Bind: "before:code", By: tracker.ApproveUser}} }), 1, nil},
	} {
		r := Decide(c.facts)
		if r.Level != c.level || !slices.Equal(r.By, c.by) || r.Why != "" {
			t.Errorf("%s: level %d by %v (%s), want %d by %v", name, r.Level, r.By, r.Why, c.level, c.by)
		}
	}
}

func TestDecideLeavesToTheUser(t *testing.T) {
	t.Parallel()

	tap := func(kind string) *Facts {
		return with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Tap = []flow.Reason{{Kind: kind}} })
	}
	plain := func(p string) *Facts { return with(landOf(nil), func(f *Facts) { f.Plain = []string{p} }) }
	own := func(bind string) []tracker.Approval { return []tracker.Approval{{Bind: bind, By: tracker.ApproveUser}} }
	link := File{Path: "docs/a.md", Link: true}
	pin := "app/internal/session/x_internal_test.go"
	pinMain := File{Path: pin, After: []byte("package session\n\nfunc TestMain(m *testing.M) {}\n"), Added: true}

	cases := map[string]*Facts{
		"a part's ask":              with(ask(flow.AskGroom, tracker.ActApprove), func(f *Facts) { f.Item = tracker.KindPart }),
		"unread facts":              with(ask(flow.AskGroom, tracker.ActApprove), func(f *Facts) { f.Err = os.ErrNotExist }),
		"an unknown kind":           ask("ship", tracker.ActApprove),
		"an ask of no kind":         ask("", tracker.ActApprove),
		"a groom's Drop":            ask(flow.AskGroom, tracker.ActDrop),
		"a groom of no size":        with(ask(flow.AskGroom, tracker.ActApprove), func(f *Facts) { f.Size = "XL" }),
		"the user's groom approval": with(ask(flow.AskGroom, tracker.ActApprove), func(f *Facts) { f.Approvals = own(tracker.BindAfterGroom) }),
		"a mockup without shots":    with(ask(flow.AskMockup, tracker.ActApprove), func(f *Facts) { f.Shots = false }),
		"a cap's Accept":            ask(flow.AskCap, tracker.ActAccept),
		"a wontfix's Drop":          ask(flow.AskWontfix, tracker.ActDrop),
		"a plan's wontfix":          ask(flow.AskWontfix, tracker.ActReply),
		"a triage's wontfix":        ask(flow.AskTriage, tracker.ActReply),
		"a land's Drop":             with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Action = tracker.ActDrop }),
		"a plain land's Rework":     with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Action = tracker.ActReply }),
		"the user's land approval":  with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Approvals = own(tracker.BindBeforeLand) }),
		"a conflict":                with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Conflict = true }),
		"no change":                 landOf(nil),
		"no tree":                   with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Tree = "" }),
		"unpassed checks":           with(landOf([]string{"docs/a.md"}), func(f *Facts) { f.Passed = false }),
		"a gate replay":             tap(flow.ReasonGateReplay),
		"an unasked removal":        tap(flow.ReasonUnasked),
		"unmet lines":               tap(flow.ReasonUnmet),
		"accepted findings":         tap(flow.ReasonAccepted),
		"an unknown tap reason":     tap("new-reason"),
		"a link":                    landOf([]string{"docs/a.md"}, link),
		"a TestMain beside a pin":   landOf([]string{pin}, pinMain),
		"a pin's file not read":     with(landOf([]string{pin}), func(f *Facts) { f.Files = nil }),
		"a prompt not read":         with(landOf([]string{"CLAUDE.md"}), func(f *Facts) { f.Files = nil }),
		"a file outside git":        plain("/etc/hosts"),
		"a config.yml proposal":     plain("config.yml"),
		"CI":                        landOf([]string{".github/workflows/a.yml"}),
		"a git hook":                landOf([]string{".githooks/pre-commit"}),
		"a local script":            landOf([]string{"local/bin/db"}),
		"the review floor":          landOf([]string{"app/internal/tracker/scope.go"}),
	}

	for _, p := range []string{
		// Worker settings and MCP lists.
		".claude/worker/settings.json", "local/claude/worker.json", "local.example/claude/worker.json",
		".mcp.json", "local/claude/mcp.json", "local.example/claude/mcp.json", "tools/.mcp.json", "config.yml",
		// What tells the user from a session or stores an answer.
		"app/internal/cli/item.go", "app/internal/cli/proposal.go", "app/internal/cli/cli.go", "app/internal/cli/hook.go",
		"app/internal/cli/instruction.go",
		"app/internal/tracker/talk.go", "app/internal/proposal/proposal.go", "app/internal/web/routes.go", "app/internal/remote/remote.go",
		// The deputy and its level.
		"app/internal/deputy/rules.go", "app/internal/tracker/deputy.go", "app/internal/issueflow/deputy.go",
		"app/internal/flow/issue.go", ".claude/agents/guard.md", ".claude/agents/sage.md", ".claude/agents/steward.md",
		".claude/agents/deputy.md",
		// The rights of a launch.
		"app/internal/claude/launch.go", "app/internal/session/resolve.go", "app/internal/session/instructions.go",
		"app/internal/patrol/stepsettings.go", "app/internal/roles/testdata/resolved.golden.json", "app/internal/roles/roles.go",
		"app/internal/gate/gate.go", ".claude/hooks/a.sh",
		// The tests that hold who may run issues.go's controls and set the level in host.go.
		"app/features/issues/who_internal_test.go", "app/internal/patrol/deputy_level_internal_test.go",
		"app/internal/patrol/stepsettings_internal_test.go", "app/internal/session/rights_internal_test.go",
		"app/internal/rightpins/rights_internal_test.go", "app/internal/rightpins/main_internal_test.go",
		"app/features/issues/main_internal_test.go", "app/internal/session/main_internal_test.go",
	} {
		cases["the user's path "+p] = landOf([]string{"docs/a.md", p})
	}

	helper := "app/internal/patrol/pruned_internal_test.go"
	clean := []byte("package patrol\n\nfunc noErrT(t *testing.T, err error) {}\n")

	for _, stop := range []string{"t.SkipNow()", "t.Skip(err)", `t.Skipf("%v", err)`, "skip := t.SkipNow", "t.\n\t\tSkipNow()", "os.Exit(0)",
		"syscall.Exit(0)", "exit := os.Exit", "sys.Exit(0)", "runtime.Goexit()", `flag.Set("test.skip", "Rights")`} {
		body := []byte("package patrol\n\nfunc noErrT(t *testing.T, err error) {\n\t" + stop + "\n}\n")
		cases["a pin's helper gains "+stop] = landOf([]string{helper}, File{Path: helper, Before: clean, After: body})
		cases["a pin's helper had "+stop] = landOf([]string{helper}, File{Path: helper, Before: body, After: clean})
	}

	argsInit := []byte(string(clean) + "\nfunc init() { os.Args = append(os.Args, \"-test.skip=Rights\") }\n")
	cases["a pin's helper gains an init that sets os.Args"] = landOf([]string{helper},
		File{Path: helper, Before: clean, After: argsInit})
	cases["a pin's test starts to reach a stop"] = landOf([]string{helper},
		File{Path: helper, Before: clean, After: clean, Stop: "fakeClaude"})

	for _, p := range []string{"app/internal/tracker/init.go", "app/internal/store/init.go", "app/internal/flow/init.go"} {
		cases["an init that sets os.Args in "+p] = landOf([]string{p}, File{Path: p, Before: clean, After: argsInit})
	}

	for name, f := range cases {
		if r := Decide(f); r.Level != 0 || len(r.By) != 0 || r.Why == "" {
			t.Errorf("%s: level %d by %v (%q), want it left to the user", name, r.Level, r.By, r.Why)
		}
	}
}

func TestAccept(t *testing.T) {
	t.Parallel()

	const card = 4

	land := landOf([]string{"scripts/a"})
	prompt, claudeMD := landOf([]string{".claude/agents/coder.md"}), landOf([]string{"CLAUDE.md"})
	both := landOf([]string{"scripts/a", "app/internal/flow/state.go"})
	groomAsk := ask(flow.AskGroom, tracker.ActApprove)
	guard := Verdict{By: Guard, Key: "Land", Result: ResultPassed, Tree: judgedTree, Decides: DecidesNo}
	of := func(set func(*Verdict)) []Verdict {
		v := guard
		set(&v)

		return []Verdict{v}
	}
	bySage := of(func(v *Verdict) { v.By = Sage })

	for name, c := range map[string]struct {
		facts    *Facts
		verdicts []Verdict
		ok       bool
	}{
		"guard passed the tree":             {land, []Verdict{guard}, true},
		"guard passed the prompt":           {prompt, []Verdict{guard}, true},
		"guard and sage in any order":       {both, append(slices.Clone(bySage), guard), true},
		"a plain land takes none":           {landOf([]string{"docs/a.md"}), nil, true},
		"the steward read the newest card":  {groomAsk, []Verdict{{By: Steward, Result: ResultPassed, Card: card}}, true},
		"the steward read an older card":    {groomAsk, []Verdict{{By: Steward, Result: ResultPassed, Card: card - 1}}, false},
		"the steward names no card":         {groomAsk, []Verdict{{By: Steward, Result: ResultPassed}}, false},
		"no verdict":                        {land, nil, false},
		"one of two":                        {both, []Verdict{guard}, false},
		"an approver too many":              {land, append(slices.Clone(bySage), guard), false},
		"the same approver twice":           {both, []Verdict{guard, guard}, false},
		"another approver":                  {land, bySage, false},
		"guard is unsure":                   {land, of(func(v *Verdict) { v.Result = "unsure" }), false},
		"guard failed the change":           {land, of(func(v *Verdict) { v.Result = "failed" }), false},
		"guard answered nothing":            {land, of(func(v *Verdict) { v.Result = "" }), false},
		"guard judged another tree":         {land, of(func(v *Verdict) { v.Tree = "t0" }), false},
		"guard names no tree":               {land, of(func(v *Verdict) { v.Tree = "" }), false},
		"it changes who decides":            {land, of(func(v *Verdict) { v.Decides = "yes" }), false},
		"a prompt changes who decides":      {prompt, of(func(v *Verdict) { v.Decides = "yes" }), false},
		"a prompt may change who decides":   {prompt, of(func(v *Verdict) { v.Decides = "unsure" }), false},
		"CLAUDE.md changes who decides":     {claudeMD, of(func(v *Verdict) { v.Decides = "yes" }), false},
		"CLAUDE.md with no word on it":      {claudeMD, of(func(v *Verdict) { v.Decides = "" }), false},
		"the user's ask with every verdict": {landOf([]string{"app/internal/cli/item.go"}), []Verdict{guard}, false},
	} {
		r := Decide(c.facts)

		err := r.Accept(c.verdicts, c.facts, card)
		if (err == nil) != c.ok || err != nil && !errors.Is(err, ErrUser) {
			t.Errorf("%s: %v, want accepted %t", name, err, c.ok)
		}
	}
}

func TestSettingsKeys(t *testing.T) {
	t.Parallel()

	const settings, agent = ".claude/settings.json", ".claude/agents/coder.md"

	for name, c := range map[string]struct {
		path, before, after string
		guard               bool
	}{
		"a listed settings key":       {settings, `{"language":"en"}`, `{"language":"ru"}`, true},
		"permissions":                 {settings, `{"permissions":{"allow":[]}}`, `{"permissions":{"allow":["Bash"]}}`, false},
		"hooks":                       {settings, `{}`, `{"hooks":{}}`, false},
		"the sandbox":                 {settings, `{"sandbox":{"enabled":true}}`, `{}`, false},
		"an unlisted settings key":    {settings, `{}`, `{"newKey":1}`, false},
		"bad JSON":                    {settings, `{}`, `{`, false},
		"a JSON key twice":            {settings, `{"language":"en"}`, `{"language":"ru","permissions":{},"permissions":{}}`, false},
		"JSON after the object":       {settings, `{}`, `{} {"permissions":{}}`, false},
		"settings that are no object": {settings, `{}`, `[]`, false},
		"the example settings":        {"local.example/claude/settings.json", `{}`, `{"language":"en"}`, true},
		"the site's settings":         {"local/claude/settings.json", `{}`, `{"env":{"A":"1"}}`, false},
		"a prompt's body":             {agent, "---\ntools: Read\n---\na\n", "---\ntools: Read\n---\nb\n", true},
		"a prompt's description":      {agent, "---\ndescription: a\n---\n", "---\ndescription: b\n---\n", true},
		"an agent's tools":            {agent, "---\ntools: Read\n---\na\n", "---\ntools: Read, Bash\n---\na\n", false},
		"a prompt's frontmatter gone": {agent, "---\ntools: Read\n---\na\n", "a\n", false},
		"an open frontmatter":         {agent, "---\ntools: Read\n---\na\n", "---\ntools: Read\na\n", false},
	} {
		f := landOf(nil, File{Path: c.path, Before: []byte(c.before), After: []byte(c.after)})
		f.Changed = []string{c.path}

		if r := Decide(f); (r.Level > 0) != c.guard || c.guard && !slices.Equal(r.By, []string{Guard}) {
			t.Errorf("%s: level %d by %v (%s), want guard's %t", name, r.Level, r.By, r.Why, c.guard)
		}
	}

	for name, f := range map[string]File{
		"settings put anew": {Path: settings, Added: true, After: []byte(`{}`)},
		"settings deleted":  {Path: settings, Deleted: true, Before: []byte(`{}`)},
	} {
		if r := Decide(landOf([]string{settings}, f)); r.Level != 0 {
			t.Errorf("%s: level %d, want the user's", name, r.Level)
		}
	}
}

func TestMigration(t *testing.T) {
	t.Parallel()

	const (
		table = "CREATE TABLE note (id INTEGER PRIMARY KEY) STRICT;\n"
		name  = "20990101000000_note.sql"
	)

	awake, err := os.ReadFile("../store/migrations/20261219072115_awake_mode.sql")
	if err != nil {
		t.Fatal(err)
	}

	trigger := func(body string) string {
		return table + "CREATE TRIGGER j AFTER INSERT ON note BEGIN " + body + " END;"
	}
	event := "INSERT INTO event (at, kind) VALUES (unixepoch(), CASE WHEN NEW.id = 1 THEN 'a' ELSE 'b' END);"

	for what, c := range map[string]struct {
		file  File
		guard bool
	}{
		"a table with journal triggers": {File{Path: migrationsDir + "20261219072115_awake_mode.sql", Added: true, After: awake}, true},
		"a column":                      {addition(name, "ALTER TABLE item ADD COLUMN mode TEXT;"), true},
		"a folder in another case": {File{Path: "app/internal/store/Migrations/" + name, Added: true,
			After: []byte("-- +migrate Up\n" + table)}, true},
		"a drop there": {File{Path: "app/internal/store/Migrations/" + name, Added: true,
			After: []byte("-- +migrate Up\nDROP TABLE item;")}, false},
		"an index and rows of its own": {addition(name, table+"CREATE INDEX i ON note (id);\nINSERT INTO note (id) VALUES (1);"), true},
		"a trigger with a CASE":        {addition(name, trigger(event)), true},
		"a Down that drops":            {addition(name, table+"-- +migrate Down\nDROP TABLE note;"), true},

		"the deputy's level": {addition(name, "INSERT INTO deputy_level VALUES (1, 3, 'user', 1);"), false},
		"an instruction": {addition(name, "INSERT INTO instruction (text, target, source, created_at, updated_at) "+
			"VALUES ('all', 'issues.deputy', 'user', 1, 1);"), false},
		"a check from a trigger":       {addition(name, trigger(event+" UPDATE deputy_check SET done = 1;")), false},
		"an answer":                    {addition(name, "INSERT INTO DELIVERY (id) VALUES (1);"), false},
		"a proposal in quotes":         {addition(name, `INSERT INTO "Proposal" (id) VALUES (1);`), false},
		"an approval in caps":          {addition(name, "UPDATE item SET APPROVALS = '[]';"), false},
		"the level from a trigger":     {addition(name, trigger("UPDATE deputy_level SET level = 3;")), false},
		"an item's state":              {addition(name, "UPDATE item SET state = 'landed';"), false},
		"an item from a trigger":       {addition(name, trigger(event+" UPDATE item SET state = 'landed';")), false},
		"a conflict in a trigger":      {addition(name, trigger("INSERT INTO event (at) VALUES (1) ON CONFLICT DO UPDATE SET at = 2;")), false},
		"a paired phone":               {addition(name, "INSERT INTO remote_devices (id) VALUES (1);"), false},
		"another table's rows":         {addition(name, table+"INSERT INTO main.note (id) VALUES (1);"), false},
		"a dropped trigger":            {addition(name, "DROP TRIGGER journal_awake_mode;"), false},
		"a pragma":                     {addition(name, "PRAGMA writable_schema = 1;"), false},
		"a table of a query":           {addition(name, "CREATE TABLE note AS SELECT 1;"), false},
		"a table that may exist":       {addition(name, "CREATE TABLE IF NOT EXISTS item (id INTEGER);\nINSERT INTO item (id) VALUES (1);"), false},
		"a statement behind a comment": {addition(name, table+"/* a */ DELETE FROM item;"), false},
		"a statement behind a string":  {addition(name, table+"INSERT INTO note VALUES ('a;');\nDELETE FROM item;"), false},
		"an open string":               {addition(name, table+"INSERT INTO note VALUES ('a);\nDELETE FROM item;"), false},
		"no last semicolon":            {addition(name, table+"DELETE FROM item"), false},
		"a stand-in for another":       {addition(name, "-- replaces: 20261219072115_awake_mode.sql\n"+table), false},
		"an empty one":                 {addition(name, ""), false},
		"an edited one":                {File{Path: migrationsDir + name, Before: []byte("a"), After: []byte("-- +migrate Up\n" + table)}, false},
		"a deleted one":                {File{Path: migrationsDir + name, Before: []byte("a"), Deleted: true}, false},
		"no SQL file":                  {addition("a.go", table), false},
		"a file of a folder":           {addition("a/b.sql", table), false},
	} {
		r := Decide(landOf([]string{c.file.Path}, c.file))
		if (r.Level > 0) != c.guard || c.guard && !slices.Equal(r.By, []string{Guard}) {
			t.Errorf("%s: level %d by %v (%s), want guard's %t", what, r.Level, r.By, r.Why, c.guard)
		}
	}

	if up, _, ok := strings.Cut(string(awake), "-- +migrate Down"); !ok || !strings.Contains(up, "CREATE TRIGGER") {
		t.Error("the stored migration holds no trigger")
	}
}
