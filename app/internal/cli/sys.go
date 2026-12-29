package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"text/tabwriter"
	"time"

	"patrol/internal/claude"
	"patrol/internal/cmux"
	"patrol/internal/config"
	"patrol/internal/dashboard"
	"patrol/internal/gate"
	"patrol/internal/journal"
	"patrol/internal/logs"
	"patrol/internal/machine"
	"patrol/internal/paths"
	"patrol/internal/patrol"
	"patrol/internal/proc"
	"patrol/internal/sandboxset"
	"patrol/internal/security"
	"patrol/internal/selfrelease"
	"patrol/internal/session"
	"patrol/internal/tasks"
	"patrol/internal/textcut"
	"patrol/internal/tracker"
	"patrol/internal/version"
)

const (
	configDirEnv = "CLAUDE_CONFIG_DIR"
	auditTail    = 20
	auditReplay  = 500
	auditGroups  = 100

	auditReasonMax = 120

	auditReplayWord = "replay"
	auditJudgeWord  = "judge"
	auditGroupsWord = "groups"
	layoutMinute    = time.DateOnly + " 15:04"
)

// RunCmd is `patrol run`: the loop the cmux sidebar starts.
type RunCmd struct{}

// Run runs the loop; closing its workspace hangs patrol up, and the signal must reach it so it can end the sessions.
func (c *RunCmd) Run(k *Ctx) error {
	k.log = new(logs.Logger)
	k.log.ToFile(paths.LogFile(k.Root))

	defer keepOnQuit()()
	defer proc.From(k.Context).HoldGroups()()

	a, err := k.Loop()
	if err != nil {
		slog.Error("patrol stopped", "err", err)

		return err
	}

	pctx, pstop := signal.NotifyContext(k.Context, syscall.SIGHUP, syscall.SIGTERM)
	defer pstop()

	a.Patrol.SetTips(k.Tips)

	if err = a.Patrol.Run(pctx); err != nil {
		slog.Error("patrol stopped", "err", err)
	}

	return err
}

// keepOnQuit logs each SIGQUIT, the terminal's quit key, instead of dying of it. Ignoring it would pass to children.
func keepOnQuit() (stop func()) {
	quits := make(chan os.Signal, 1)
	signal.Notify(quits, syscall.SIGQUIT)

	done := make(chan struct{})

	var wg sync.WaitGroup

	wg.Go(func() {
		for {
			select {
			case sig := <-quits:
				slog.Warn("patrol got SIGQUIT and keeps running", "signal", sig.String())
			case <-done:
				return
			}
		}
	})

	return func() {
		signal.Stop(quits)
		close(done)
		wg.Wait()
	}
}

// ClaudeCmd is `patrol claude`.
type ClaudeCmd struct {
	Profile string   `default:"patrol" help:"the profile to run on: patrol, work or a name under profiles"`
	Args    []string `arg:"" optional:"" passthrough:"" name:"args" help:"passed to claude"`
}

// Run replaces patrol with claude.
func (c *ClaudeCmd) Run(k *Ctx) error {
	dir, err := profileConfigDir(k.Parser, c.Profile)
	if err != nil {
		return err
	}

	return claudeCmd(k.Root, dir, c.Args)
}

// profileConfigDir is the claude config dir of profile.
func profileConfigDir(parser func() (*config.YAML, error), profile string) (string, error) {
	p, err := parser()
	if err != nil {
		return "", err
	}

	profiles, err := config.ReadOptional(p, "claude:profiles", new(session.Profiles))
	if err != nil {
		return "", err
	}

	if !profiles.Known(profile) {
		return "", fmt.Errorf("%w: no profile %q", session.ErrProfiles, profile)
	}

	return profiles.Dir(profile), nil
}

// SendCmd is `patrol send`.
type SendCmd struct {
	Command []string `arg:"" name:"cmd" help:"the sidebar command"`
}

// Run hands the command to the running patrol.
func (c *SendCmd) Run(*Ctx) error { return patrol.Send(strings.Join(c.Command, " ")) }

// FlowCmd is `patrol flow`.
type FlowCmd struct{}

// Run prints the lifecycle.
func (c *FlowCmd) Run(*Ctx) error {
	fmt.Print(tasks.FlowText())

	return nil
}

// VersionCmd is `patrol version`.
type VersionCmd struct{}

// Run prints the build.
func (c *VersionCmd) Run(k *Ctx) error {
	rev, dirty := version.Base()
	build := version.String()

	if rev != "" && !dirty {
		// A git error leaves the line without a tag; BuildStatus says what it could not compare.
		if tag, err := selfrelease.TagOf(k.Context, k.Root, rev); err == nil && tag != "" {
			build = tag + " · " + build
		}
	}

	fmt.Println(build, "·", patrol.BuildStatus(k.Context, k.Root, rev, dirty))

	board := dashboard.BoardPath(filepath.Join(k.Root, paths.RunDir))

	running, live := dashboard.RunningBuild(board, time.Now())
	if !live {
		fmt.Println("running: patrol is not running")

		return nil
	}

	fmt.Println("running", running, "·", patrol.RunningStatus(k.Context, k.Root, running, rev))

	if pending := dashboard.SavedReload(board, time.Now()); pending != nil {
		fmt.Println(patrol.PendingLine(pending))
	}

	return nil
}

// ReposSyncCmd is `patrol repos-sync`.
type ReposSyncCmd struct {
	Repos []string `arg:"" optional:"" name:"repo" help:"checkouts to sync; all without it"`
}

// Run fetches the checkouts.
func (c *ReposSyncCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	resolved := make([]string, 0, len(c.Repos))

	for _, r := range c.Repos {
		path, rerr := resolveRepo(a, r)
		if rerr != nil {
			return rerr
		}

		noteExpanded(r, path)

		resolved = append(resolved, path)
	}

	lines, moved, n, err := a.Paths.Sync(k.Context, resolved)
	for _, l := range lines {
		fmt.Println(l)
	}

	fmt.Printf("checked %d checkouts\n", n)

	for _, r := range moved {
		R, rerr := a.Paths.Repo(r)
		if rerr != nil || !a.Tasks.HasRefresh(R) {
			continue
		}

		if derr := detach("repos-refresh", r); derr != nil {
			fmt.Printf("refresh fail %s: %v\n", r, derr)
		}
	}

	return err
}

// ReposRefreshCmd is the hidden `patrol repos-refresh`, which `repos-sync` starts for a moved checkout.
type ReposRefreshCmd struct {
	Repo string `arg:"" help:"checkout path under the repos dir"`
}

// Run runs the repo's refresh commands; their log is under .run.
func (c *ReposRefreshCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	return a.Tasks.RefreshCheckout(k.Context, c.Repo)
}

// AuditCmd is `patrol audit`.
type AuditCmd struct {
	Args     []string `arg:"" optional:"" name:"[all|allow|replay|judge|groups] [N]" help:"all, every judged call and every finished MCP call; allow, the allowed; replay, the last N calls judged again by the current policy (500); judge, the calls on stdin as JSON judged by this build, their verdicts printed as JSON, without the database; groups, the last N refusals by role and reason (100); N, how many (20)"`
	Session  string   `help:"only the calls of session NAME"`
	Item     int64    `help:"only the calls of the steps of item ID"`
	Agent    string   `help:"only the calls of AGENT's sessions, its chats included"`
	Kind     string   `help:"only the calls of one kind: kubernetes, database, logs, forge, git, patrol or other"`
	Target   string   `help:"only the calls on this kube context, database, repo or gateway"`
	Status   string   `help:"only the calls that ended ok, failed, interrupted, background or unknown"`
	Text     string   `help:"only the calls whose command holds TEXT"`
	Took     bool     `help:"the hook's run time by session, median and p90, instead of the calls"`
	Days     int      `default:"1" help:"with --took, the last N days"`
	Settings string   `help:"with judge, the Claude settings file whose Bash deny rules replace the root's"`
}

// Run prints judged calls: refusals by default; `replay` prints the calls the current policy judges otherwise,
// `groups` the refusals by role and reason.
func (c *AuditCmd) Run(k *Ctx) error {
	if c.Took {
		return c.printTook(k)
	}

	var word string
	if len(c.Args) > 0 {
		word = c.Args[0]
	}

	if word == auditJudgeWord {
		if len(c.Args) > 1 || c.Session != "" || c.Item != 0 || c.filtered() {
			return errUsage
		}

		return auditJudge(k.Context, k.Root, k.Parser, k.caller().session, c.Settings, os.Stdin, os.Stdout)
	}

	if c.Settings != "" {
		return errUsage
	}

	var (
		verdict string
		n       int
		err     error
	)

	switch word {
	case auditReplayWord:
		n, err = replayArgs(c.Args[1:], auditReplay)
	case auditGroupsWord:
		verdict = gate.Deny
		n, err = replayArgs(c.Args[1:], auditGroups)
	default:
		def := gate.Deny
		if c.filtered() {
			def = ""
		}

		verdict, n, err = auditArgs(c.Args, def)
	}

	if err != nil {
		return err
	}

	filter, err := c.filter(verdict)
	if err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	calls, err := a.Audit.ListBy(k.Context, filter, n)
	if err != nil {
		return err
	}

	switch word {
	case auditReplayWord:
		env, eerr := replayEnv(k.Context, k.Root, k.Parser, "")
		if eerr != nil {
			return eerr
		}

		printReplay(os.Stdout, gate.Replay(calls, env))
	case auditGroupsWord:
		printRefusalGroups(os.Stdout, gate.GroupRefusals(calls))
	default:
		for i := range slices.Backward(calls) {
			printAuditCall(&calls[i])
		}
	}

	return nil
}

// filtered says a filter that searches all calls, not only refusals, is set.
func (c *AuditCmd) filtered() bool { return c.Agent+c.Kind+c.Target+c.Status+c.Text != "" }

// filter is the calls the flags name, with verdict.
func (c *AuditCmd) filter(verdict string) (gate.CallFilter, error) {
	statuses := []string{"", gate.StatusOK, gate.StatusFailed, gate.StatusInterrupted, gate.StatusBackground, gate.StatusUnknown}
	if c.Kind != "" && !slices.Contains(gate.Kinds(), c.Kind) || !slices.Contains(statuses, c.Status) {
		return gate.CallFilter{}, errUsage
	}

	f := gate.CallFilter{Verdict: verdict, Session: c.Session, Kind: c.Kind, Target: c.Target, Status: c.Status, Text: c.Text}
	if c.Item > 0 {
		f.Prefix = fmt.Sprintf("item:%d:", c.Item)
	}

	if c.Agent != "" {
		f.Who = func(session string) bool { return journal.Member(session) == c.Agent }
	}

	return f, nil
}

// printRefusalGroups prints per group its count, role and capped reason, then its call ids.
func printRefusalGroups(w io.Writer, groups []gate.RefusalGroup) {
	total := 0

	for _, g := range groups {
		total += len(g.IDs)
		reason := textcut.Cut(strings.Join(strings.Fields(g.Reason), " "), auditReasonMax)
		fmt.Fprintf(w, "%d %s: %s\n ", len(g.IDs), g.Role, reason)

		for _, id := range g.IDs {
			fmt.Fprintf(w, " #%d", id)
		}

		fmt.Fprintln(w)
	}

	fmt.Fprintf(w, "total %d in %d groups; `scripts/patrol record show call ID` prints one call in full\n", total, len(groups))
}

func (c *AuditCmd) printTook(k *Ctx) error {
	if len(c.Args) > 0 || c.Session != "" || c.Item != 0 || c.filtered() || c.Days <= 0 {
		return errUsage
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	stats, err := a.Audit.TookStats(k.Context, time.Now().AddDate(0, 0, -c.Days).Unix())
	if err != nil {
		return err
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0) //nolint:mnd // column padding
	fmt.Fprintln(w, "session\tn\tmedian ms\tp90 ms")

	for _, s := range stats {
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\n", cmp.Or(s.Session, "-"), s.N, s.MedianMS, s.P90MS)
	}

	if err = w.Flush(); err != nil {
		return fmt.Errorf("print call times: %w", err)
	}

	return nil
}

// replayArgs is N of `audit replay [N]` and `audit groups [N]`: at most one positive integer, def by default.
func replayArgs(args []string, def int) (int, error) {
	switch len(args) {
	case 0:
		return def, nil
	case 1:
		if n, err := strconv.Atoi(args[0]); err == nil && n > 0 {
			return n, nil
		}
	}

	return 0, errUsage
}

var errJudgeSession = errors.New("audit judge: patrol runs it, no session")

// replayEnv is the Env each replayed call's session is judged against, before its snapshot is restored; settings, when
// set, is the Claude settings file whose Bash deny rules replace the root's. It opens no database.
func replayEnv(ctx context.Context, root string, parser func() (*config.YAML, error), settings string) (func(string) gate.Env, error) {
	h, err := openHookConfig(root, parser)
	if err != nil {
		return nil, err
	}

	addr, err := h.web.Address()
	if err != nil {
		return nil, err
	}

	var denies []string

	if settings != "" {
		if _, err = os.Stat(settings); err != nil {
			return nil, fmt.Errorf("audit judge: %w", err)
		}

		denies = bashDenies(settings)
	}

	return func(name string) gate.Env {
		env := judgeEnv(ctx, h, addr, name)
		if settings != "" {
			env.BashDenies = denies
		}

		return env
	}, nil
}

// auditJudge judges the calls on in, a JSON list, and writes their verdicts to out as JSON; caller is the session
// running it, refused when set.
func auditJudge(ctx context.Context, root string, parser func() (*config.YAML, error), caller, settings string,
	in io.Reader, out io.Writer) error {
	if caller != "" {
		return errJudgeSession
	}

	var calls []gate.Call
	if err := json.NewDecoder(in).Decode(&calls); err != nil {
		return fmt.Errorf("audit judge: read calls: %w", err)
	}

	env, err := replayEnv(ctx, root, parser, settings)
	if err != nil {
		return err
	}

	if err = json.NewEncoder(out).Encode(gate.Judge(calls, env)); err != nil {
		return fmt.Errorf("audit judge: %w", err)
	}

	return nil
}

func printReplay(w io.Writer, res gate.ReplayResult) {
	for _, sec := range []struct {
		title  string
		drifts []gate.Drift
	}{{"newly allowed", res.NewlyAllowed}, {"newly refused", res.NewlyRefused}} {
		fmt.Fprintf(w, "%s: %d\n", sec.title, len(sec.drifts))

		for i := range sec.drifts {
			d := &sec.drifts[i]
			fprintAuditCall(w, &d.Call)
			fmt.Fprintf(w, "  was %s, now %s\n", verdictName(d.Was), verdictName(d.Now))

			if d.Now == gate.Deny {
				fmt.Fprintf(w, "  %s\n", d.Reason)
			}
		}
	}

	fmt.Fprintf(w, "total %d, skipped %d (redacted or not Bash), no snapshot %d\n", res.Total, res.Skipped, res.NoSnapshot)
}

func verdictName(v string) string {
	if v == "" {
		return "rules"
	}

	return v
}

func auditArgs(args []string, def string) (verdict string, n int, err error) {
	verdict, n = def, auditTail

	for _, arg := range args {
		switch arg {
		case "all":
			verdict = ""
		case "allow", "allowed":
			verdict = gate.Allow
		case "deny", "denied":
			verdict = gate.Deny
		default:
			k, err := strconv.Atoi(arg)
			if err != nil || k <= 0 {
				return "", 0, errUsage
			}

			n = k
		}
	}

	return verdict, n, nil
}

func printAuditCall(c *gate.Call) { fprintAuditCall(os.Stdout, c) }

func fprintAuditCall(w io.Writer, c *gate.Call) {
	who := c.Session
	if who == "" {
		who = "-"
	}

	v, prompt := verdictName(c.Verdict), "$ "
	if c.Tool != "" && c.Tool != toolBash {
		v, prompt = "mcp", ""
	}

	took := "-"
	if c.TookMS.Valid {
		took = fmt.Sprintf("%dms", c.TookMS.Int64)
	}

	kind := cmp.Or(c.Kind, "-")
	if c.Target != "" {
		kind += " " + c.Target
	}

	fmt.Fprintf(w, "%s %-5s %s %s #%d %s\n  %s%s\n", time.Unix(c.At, 0).Format("01-02 15:04"), v, who, took, c.ID, kind, prompt, c.Command)

	if c.Verdict == gate.Deny {
		fmt.Fprintf(w, "  %s\n", c.Reason)

		return
	}

	outcome := cmp.Or(c.Status, "unknown")
	if c.ExitCode.Valid {
		outcome += fmt.Sprintf(" · exit %d", c.ExitCode.Int64)
	}

	if c.RunMS.Valid {
		outcome += fmt.Sprintf(" · ran %dms", c.RunMS.Int64)
	}

	if c.InputBytes.Valid {
		outcome += fmt.Sprintf(" · input %dB", c.InputBytes.Int64)
	}

	fmt.Fprintf(w, "  %s\n", outcome)
}

// SecurityCmd is `patrol security`.
type SecurityCmd struct{}

// Run runs the checks, stores them and prints one line each; a failing check outside the user's own files exits 1.
func (c *SecurityCmd) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}

	bin, err := os.Executable()
	if err != nil {
		return fmt.Errorf("executable: %w", err)
	}

	host := a.GitLab.Host()

	genv := gateEnv(k.Context, a.Roles, a.Paths, a.Gate, a.Web.Addr())

	entries, err := pageEntries(a, &genv)
	if err != nil {
		return err
	}

	sources, err := externalSources(a)
	if err != nil {
		return err
	}

	results := security.Run(k.Context, &security.Env{
		Gate: genv, Home: home, Bin: bin, Pins: a.Security.Pins,
		Derived:  map[string][]string{security.PinRoot: append([]string{host}, a.Kube.Prometheus()...), security.PinWorker: {host}},
		DenyRead: a.Security.DenyRead, Protected: a.Gate.Protected, ClaudeDirs: a.Sessions.ConfigDirs(),
		REPL: "/Applications/cmux.app/Contents/Resources/browser-repl", ProbeTimeout: a.Security.ProbeTimeout, ReplTimeout: a.Security.ReplTimeout,
		Entries: entries, LocalSources: sources,
	})
	if err := security.Save(k.Context, a.DB, time.Now(), results); err != nil {
		return err
	}

	return printSecurity(results)
}

// SecurityStoredCmd is `patrol security-stored`.
type SecurityStoredCmd struct{}

// Run prints the stored results as SecurityCmd does; it opens patrol.db read-only and never builds the app.
func (c *SecurityStoredCmd) Run(k *Ctx) error {
	ro, _, err := k.readDB()
	if err != nil {
		return err
	}
	defer func() { _ = ro.Close() }()

	at, results, err := security.Load(k.Context, ro)
	if err != nil {
		return err
	}

	if at.IsZero() {
		fmt.Println("no security run is stored")

		return nil
	}

	fmt.Printf("run at %s\n", at.Format(time.RFC3339))

	return printSecurity(results)
}

// printSecurity prints one line per result; a failing one outside the user's own files is exit 1.
func printSecurity(results []security.Result) error {
	failed := false

	for _, r := range results {
		if r.OK {
			fmt.Printf("ok   %s/%s: %s\n", r.Area, r.ID, r.What)

			continue
		}

		fmt.Printf("FAIL %s/%s: %s\n     %s\n", r.Area, r.ID, r.What, strings.ReplaceAll(r.Detail, "\n", "\n     "))

		failed = failed || !r.Global
	}

	if failed {
		return exitError{errors.New("security checks failed"), 1}
	}

	return nil
}

// ChecksCmd is `patrol checks`.
type ChecksCmd struct {
	Profile ChecksProfile `cmd:"" help:"in an issue's plan or code step: runs a package's tests outside the sandbox on a base commit of main and on HEAD and prints each test's times and the difference; HEAD is main's head in the plan step, which never measures the worktree, and your worktree in the code step; --mode splits a long package across calls; --runs N alternates the sides N times, prints each run's wall and the medians and cuts the test table; a measurement longer than the call's wait goes on detached, and exit 75 means run the same command again"`
	Vitest  ChecksVitest  `cmd:"" help:"in an issue's lead, coder or reviewer step: runs vitest files outside the sandbox one file at a time, or with --workers N on N workers, and with --runs N alternates the sides N times and prints each file's median; it prints each file's tests time and test count; coder and reviewer run your worktree and its merge-base with main and get the test names missing and new, the lead runs main only; run it with the Bash timeout at 600000; a run longer than the call's wait goes on detached, and exit 75 means run the same command again"`
	JSON    ChecksJSON    `cmd:"" name:"json" help:"in a part's checks step: parses the JSON files the branch changed against origin's default branch, deleted and linked files skipped, and prints a summary; exit 1 when one does not parse"`
	Main    ChecksMain    `cmd:"" help:"the last -n recorded warm runs of main's checks, newest first, each command with its result, start time and seconds; it lists only finished recorded runs: a running run and one cut by a reload or stop are not listed (patrol log --grep 'main checks' shows their command starts)"`
	Code    ChecksCode    `cmd:"" help:"times the test and lint Bash calls of issue code steps, per step and as medians; a step whose log is cut (an item closed longer ago than step_log_keep) or gone is skipped"`

	Run    ChecksRun    `cmd:"" default:"1" help:"runs every checks check and prints each that fails; exit 1 when one does"`
	Times  ChecksTimes  `cmd:"" help:"medians and maxima of N issue checks steps (the last, or with --oldest the first) per Go package, Go test and vitest file, slowest first; --after or --oldest reads passed steps only; ran is the steps with a time out of the steps read: a vitest file counts every step where it ran in a passed command (steps recorded before files were all kept hold only the 10 slowest files), a Go test only the hits in each command's slowest-tests list"`
	Wall   ChecksWall   `cmd:"" help:"one line per passed issue checks step (wall, waited, the run's peak memory, the checks runs running at its start when recorded, seconds of each command with its cores as /Nc when recorded and its peak memory, and seconds and peak MiB of the ui-check scripts typecheck, knip, lint, format and test), the median seconds and peak per make target and other command, the run's median peak and each script's medians, the reload times and the last changes of the issues and machine settings; --pkg adds one Go package's build, link and run to each step line; --triggers, with --pkg, adds each step's changed Go packages and the package's test deps they touched, then ranks the deps by the reruns they triggered, a batch run counted once; the deps are those of the current checkout, and files marked landed are the final commit's, an approximation of the step's; --after and --before split at a time, --after also names the first reload after it"`
	Stress ChecksStress `cmd:"" help:"an issue's code step only: runs the whole Go package of the worktree under load, --count times with --parallel tests at once (--race builds with the race detector), and shows the runs, failures and first failure output only of the tests --tests names or --run matches, with the number of other failed tests; an unfinished run is a failure shown with its cause and log; run it with the Bash timeout at 600000, lower --count when it does not fit; one stress run at a time on the Mac"`
	Lint   ChecksLint   `cmd:"" help:"an issue's code step only: runs app-vet and app-lint of the worktree on the named app/ packages outside the sandbox; run it with the Bash timeout at 600000; a run longer than the call's wait goes on detached, and exit 75 means run the same command again"`
	Sample ChecksSample `cmd:"" help:"the sample of the job usage/checks-time: the newest passed issue checks steps run by patrol, only those of the newest one's checks.commands mode, each with its run time without the wait for a slot, then the median and max; --started-after or --after-land keeps only checks started from then on, and the output says how many of the wanted N came"`
}

// ChecksSample is `patrol checks sample`.
type ChecksSample struct {
	Last         int    `short:"n" name:"last" default:"20" help:"how many steps to take, as the job's n"`
	StartedAfter string `name:"started-after" help:"only checks started at or after TIME (RFC3339 or 'YYYY-MM-DD HH:MM', local)"`
	AfterLand    string `name:"after-land" help:"only checks started at or after the land of this commit (7 or more characters of its sha); unknown to patrol is an error"`
}

// Run prints the sample, its median and max, and how many steps it holds of the wanted n.
func (c *ChecksSample) Run(k *Ctx) error {
	if c.StartedAfter != "" && c.AfterLand != "" {
		return fmt.Errorf("%w: --started-after and --after-land are exclusive", errUsage)
	}

	if c.Last < 1 {
		return fmt.Errorf("%w: -n is 1 or more", errUsage)
	}

	from, err := parseWallTime(c.StartedAfter)
	if err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	bound := "no bound"

	switch {
	case c.AfterLand != "":
		if from, err = a.Tracker.LandedCommitAt(k.Context, c.AfterLand); err != nil {
			return fmt.Errorf("%w: %w", errUsage, err)
		}

		bound = fmt.Sprintf("started at or after the land of %s at %s", c.AfterLand, time.Unix(from, 0).Format(layoutMinute))
	case from != 0:
		bound = "started at or after " + time.Unix(from, 0).Format(layoutMinute)
	}

	sample, err := a.Tracker.CheckSample(k.Context, c.Last, from)
	if err != nil {
		return err
	}

	printSample(os.Stdout, &sample, c.Last, bound)

	return nil
}

func printSample(w io.Writer, s *tracker.CheckSample, n int, bound string) {
	_, _ = fmt.Fprintf(w, "passed issue checks steps run by patrol, %s, newest step first (wall without the wait, seconds):\n", bound)

	for _, st := range s.Steps {
		_, _ = fmt.Fprintf(w, "  #%d step %d ended %s wall=%d\n", st.Item, st.Step, time.Unix(st.Ended, 0).Format("2006-01-02 15:04:05"), st.Wall)
	}

	_, _ = fmt.Fprintf(w, "\ncollected %d of %d; %d steps fit the filter\n", len(s.Steps), n, s.Matching)

	if len(s.Steps) == 0 {
		return
	}

	_, _ = fmt.Fprintf(w, "median %d max %d\n", s.Median, s.Max)

	if len(s.Steps) < n {
		_, _ = fmt.Fprintf(w, "the sample is short: %d of the %d the job takes\n", len(s.Steps), n)
	}
}

// ChecksWall is `patrol checks wall`.
type ChecksWall struct {
	Last   int    `short:"n" name:"last" default:"20" help:"how many passed issue checks steps to read: the latest, or with --oldest the first"`
	Before string `help:"only steps that ended before TIME (RFC3339 or 'YYYY-MM-DD HH:MM', local)"`
	After  string `help:"only steps that ended at or after TIME (RFC3339 or 'YYYY-MM-DD HH:MM', local)"`
	Oldest bool   `name:"oldest" help:"take the first N steps and print them oldest first"`
	Pkg    string `name:"pkg" help:"a Go import path or its suffix after a slash (internal/runner): each step line also ends with that package's build, link and run in seconds, unknown for a build or link not recorded, and pkg=no-data for a step that recorded no times for it (its tests were cached or not run)"`

	Triggers bool `name:"triggers" help:"needs --pkg: under each step line the changed Go packages, whether the package reran and which of its test deps the change touched, then the deps ranked by the reruns they triggered"`
}

func parseWallTime(s string) (int64, error) {
	if s == "" {
		return 0, nil
	}

	for _, layout := range []string{time.RFC3339, layoutMinute, time.DateOnly} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil { //nolint:gosmopolitan // a typed time is the user's local time
			return t.Unix(), nil
		}
	}

	return 0, fmt.Errorf("%w: time %q is no RFC3339, `2006-01-02 15:04` or date", errUsage, s)
}

// Run prints one line per passed issue checks step, the medians, the last reload times and, with --after, the first reload after it.
func (c *ChecksWall) Run(k *Ctx) error {
	after, err := parseWallTime(c.After)
	if err != nil {
		return err
	}

	before, err := parseWallTime(c.Before)
	if err != nil {
		return err
	}

	if c.Triggers && c.Pkg == "" {
		return fmt.Errorf("%w: --triggers needs --pkg", errUsage)
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	steps, err := a.Tracker.CheckStepsBetween(k.Context, c.Last, after, before, c.Oldest)
	if err != nil {
		return fmt.Errorf("checks steps: %w", err)
	}

	restarts, err := a.Tracker.Restarts(k.Context, 0)
	if err != nil {
		return err
	}

	lines, medians, scripts := tracker.AggregateWall(steps)

	lowPower, unread, err := lowPowerSteps(k.Context, machine.NewRepository(a.Read), steps)
	if err != nil {
		return err
	}

	for i := range lines {
		lines[i].LowPower = lowPower[i]
	}

	pkg := ""

	var report *tracker.TriggerReport

	if c.Pkg != "" {
		full, times, perr := tracker.WallPackage(steps, c.Pkg)
		if perr != nil {
			return fmt.Errorf("%w: %w", errUsage, perr)
		}

		for i := range lines {
			lines[i].Pkg = times[i]
		}

		pkg = cmp.Or(full, c.Pkg)

		if c.Triggers {
			if pkg, report, err = triggerReport(k.Context, a.Tracker, a.Paths.Root, cmp.Or(full, "./"+c.Pkg), steps); err != nil {
				return err
			}

			for i := range lines {
				lines[i].Trigger = &report.Lines[i]
			}
		}
	}

	printWall(os.Stdout, lines, medians, scripts, restarts, after, c.Oldest, pkg)
	printLowPowerUnread(os.Stdout, unread, len(steps))

	changes, err := a.WallSettingChanges(k.Context, wallSettings)
	if err != nil {
		return err
	}

	printSettingChanges(os.Stdout, changes)

	if report != nil {
		printTriggers(os.Stdout, pkg, report)
	}

	return nil
}

func printSettingChanges(w io.Writer, changes []tracker.SettingChange) {
	_, _ = fmt.Fprintln(w, "\nsetting changes of issues and machine, newest first:")

	if len(changes) == 0 {
		_, _ = fmt.Fprintln(w, "  none")
	}

	for _, c := range changes {
		_, _ = fmt.Fprintf(w, "  %s %s.%s %s → %s (%s)\n",
			time.Unix(c.At, 0).Format("2006-01-02 15:04:05"), c.Section, c.Key, c.Old, c.New, c.Source)
	}
}

const (
	wallRestarts = 10
	wallSettings = 10
	unknownLabel = "unknown"
)

// firstStart is the earliest of restarts, newest first, at or after the time.
func firstStart(restarts []int64, after int64) (int64, bool) {
	for _, at := range slices.Backward(restarts) {
		if at >= after {
			return at, true
		}
	}

	return 0, false
}

// eachScript calls f on the ui-check scripts of m in the order printWall shows them.
func eachScript(m map[string]tracker.ScriptRun, f func(name string, s tracker.ScriptRun)) {
	for _, name := range []string{"typecheck", "knip", "lint", "format", "test"} {
		if s, ok := m[name]; ok {
			f(name, s)
		}
	}
}

func peakText(mib int) string {
	if mib == 0 {
		return unknownLabel
	}

	return fmt.Sprintf("%dMiB", mib)
}

func printWall(w io.Writer, lines []tracker.WallLine, medians map[string]float64, scripts map[string]tracker.ScriptRun,
	restarts []int64, after int64, oldest bool, pkg string,
) {
	stamp := func(at int64) string { return time.Unix(at, 0).Format("2006-01-02 15:04:05") }
	cmds := slices.Sorted(maps.Keys(medians))

	order := "newest"
	if oldest {
		order = "oldest"
	}

	_, _ = fmt.Fprintf(w, "passed issue checks steps, %s first (seconds):\n", order)

	if pkg != "" {
		_, _ = fmt.Fprintf(w, "package %s: build, link and run per step\n", pkg)
	}

	if len(lines) == 0 {
		_, _ = fmt.Fprintln(w, "no data yet")
	}

	for _, l := range lines {
		var b strings.Builder

		for _, cmd := range cmds {
			if s, ok := l.Cmds[cmd]; ok {
				_, _ = fmt.Fprintf(&b, " %s=%d", cmd, s)

				if sh, ok := l.Shares[cmd]; ok {
					_, _ = fmt.Fprintf(&b, "/%dc", sh.CPUs)
				}

				_, _ = fmt.Fprintf(&b, "/%s", peakText(l.Peaks[cmd]))
			}
		}

		eachScript(l.Scripts, func(name string, s tracker.ScriptRun) {
			_, _ = fmt.Fprintf(&b, " %s=%.1f/%s", name, s.Seconds, peakText(s.PeakMiB))
		})

		if pkg != "" {
			b.WriteString(pkgText(l.Pkg))
		}

		runs := ""
		if l.Runs > 0 {
			runs = fmt.Sprintf(" runs=%d", l.Runs)
		}

		if l.LowPower {
			b.WriteString(" low-power")
		}

		_, _ = fmt.Fprintf(w, "  #%d %s wall=%d waited=%d peak=%s%s%s\n",
			l.Item, stamp(l.Ended), l.Wall, l.Waited, peakText(l.Peak), runs, b.String())

		if l.Trigger != nil {
			_, _ = fmt.Fprintln(w, triggerText(l.Trigger))
		}
	}

	_, _ = fmt.Fprintf(w, "\nmedian over %d steps:\n", len(lines))

	peaks, runPeak := tracker.WallPeaks(lines)

	for _, cmd := range cmds {
		_, _ = fmt.Fprintf(w, "  %s %.1f peak %s\n", cmd, medians[cmd], peakText(peaks[cmd]))
	}

	_, _ = fmt.Fprintf(w, "  run peak %s\n", peakText(runPeak))

	eachScript(scripts, func(name string, s tracker.ScriptRun) {
		_, _ = fmt.Fprintf(w, "  %s %.1f peak %s\n", name, s.Seconds, peakText(s.PeakMiB))
	})

	printReloads(w, stamp, restarts, after)
}

// pkgText is the line's package times; an unrecorded build or link is unknown.
func pkgText(p *tracker.PackageTime) string {
	if p == nil {
		return " pkg=no-data"
	}

	sec := func(v float64) string {
		if v == 0 {
			return unknownLabel
		}

		return fmt.Sprintf("%.1f", v)
	}

	return fmt.Sprintf(" build=%s link=%s run=%.1f", sec(p.Build), sec(p.Link), p.Run)
}

func printReloads(w io.Writer, stamp func(int64) string, restarts []int64, after int64) {
	_, _ = fmt.Fprintf(w, "\nreloads (loop starts), newest first:\n")

	if len(restarts) == 0 {
		_, _ = fmt.Fprintln(w, "  none")
	}

	for _, at := range restarts[:min(len(restarts), wallRestarts)] {
		_, _ = fmt.Fprintf(w, "  %s\n", stamp(at))
	}

	if after == 0 {
		return
	}

	_, _ = fmt.Fprintf(w, "\nfirst reload at or after %s: ", stamp(after))

	if at, ok := firstStart(restarts, after); ok {
		_, _ = fmt.Fprintln(w, stamp(at))
	} else {
		_, _ = fmt.Fprint(w, "none\n")
	}
}

// lowPowerSlack reaches back for the sample taken just before a step, one machine job period.
const lowPowerSlack = time.Minute

// lowPowerSteps says of each step whether a machine sample of its time had Low Power Mode on, and counts the steps with
// no reading at all.
func lowPowerSteps(ctx context.Context, repo *machine.Repository, steps []tracker.Step) (on []bool, unread int, err error) {
	on = make([]bool, len(steps))
	if len(steps) == 0 {
		return on, 0, nil
	}

	from := slices.MinFunc(steps, func(a, b tracker.Step) int { return cmp.Compare(a.Started, b.Started) }).Started

	samples, err := repo.Since(ctx, time.Unix(from, 0).Add(-lowPowerSlack))
	if err != nil {
		return nil, 0, err
	}

	for i := range steps {
		start, end := time.Unix(steps[i].Started, 0).Add(-lowPowerSlack), time.Unix(steps[i].Ended, 0)
		read := false

		for j := range samples {
			s := &samples[j]
			if s.LowPower == nil || s.At.Before(start) || s.At.After(end) {
				continue
			}

			read = true
			on[i] = on[i] || *s.LowPower
		}

		if !read {
			unread++
		}
	}

	return on, unread, nil
}

// printLowPowerUnread counts the steps that cannot be told from ones with the mode off.
func printLowPowerUnread(w io.Writer, unread, steps int) {
	if unread > 0 {
		_, _ = fmt.Fprintf(w, "\nno Low Power Mode reading for %d of %d steps\n", unread, steps)
	}
}

// printLowPowerTimes names the items of the steps taken in Low Power Mode, ahead of the tables that hold their times.
func printLowPowerTimes(w io.Writer, steps []tracker.Step, on []bool, unread int) {
	var items []string

	for i := range steps {
		if on[i] {
			items = append(items, fmt.Sprintf("#%d", steps[i].Item))
		}
	}

	if len(items) > 0 {
		_, _ = fmt.Fprintf(w, "%d steps in Low Power Mode: %s\n", len(items), strings.Join(items, " "))
	}

	printLowPowerUnread(w, unread, len(steps))

	if len(items) > 0 || unread > 0 {
		_, _ = fmt.Fprintln(w)
	}
}

// ChecksTimes is `patrol checks times`.
type ChecksTimes struct {
	Last   int    `short:"n" name:"last" default:"40" help:"how many issue checks steps to read: the latest, or with --oldest the first; with --after or --oldest, passed steps only"`
	After  string `help:"only passed steps that ended at or after TIME (RFC3339 or 'YYYY-MM-DD HH:MM', local)"`
	Oldest bool   `name:"oldest" help:"take the first N passed steps"`
}

// Run prints the time tables of N issue checks steps.
func (c *ChecksTimes) Run(k *Ctx) error {
	after, err := parseWallTime(c.After)
	if err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	steps, err := c.steps(k.Context, a.Tracker, after)
	if err != nil {
		return fmt.Errorf("checks steps: %w", err)
	}

	lowPower, unread, err := lowPowerSteps(k.Context, machine.NewRepository(a.Read), steps)
	if err != nil {
		return err
	}

	times := tracker.AggregateTimes(steps)
	printLowPowerTimes(os.Stdout, steps, lowPower, unread)
	printTimes(os.Stdout, &times)

	return nil
}

func (c *ChecksTimes) steps(ctx context.Context, s *tracker.Store, after int64) ([]tracker.Step, error) {
	if after == 0 && !c.Oldest {
		return s.CheckSteps(ctx, c.Last)
	}

	return s.CheckStepsBetween(ctx, c.Last, after, 0, c.Oldest)
}

func printTimes(w io.Writer, t *tracker.Times) {
	const none = "no data yet"

	ran := func(n int) string { return fmt.Sprintf("%d/%d", n, t.Steps) }
	pair := func(med, mx float64) string { return fmt.Sprintf("%.1f / %.1f", med, mx) }

	_, _ = fmt.Fprintf(w, "Go packages, seconds (median / max):\n")

	if len(t.Packages) == 0 {
		_, _ = fmt.Fprintln(w, none)
	}

	for _, p := range t.Packages {
		_, _ = fmt.Fprintf(w, "  %-14s build %-12s link %-12s run %-12s %s\n", ran(p.Runs),
			pair(p.BuildMedian, p.BuildMax), pair(p.LinkMedian, p.LinkMax), pair(p.RunMedian, p.RunMax), p.Pkg)
	}

	_, _ = fmt.Fprintf(w, "\nGo tests, seconds (median / max):\n")

	if len(t.Tests) == 0 {
		_, _ = fmt.Fprintln(w, none)
	}

	for _, x := range t.Tests {
		_, _ = fmt.Fprintf(w, "  %-14s %-14s %s %s\n", ran(x.Runs), pair(x.Median, x.Max), x.Pkg, x.Test)
	}

	_, _ = fmt.Fprintf(w, "\nvitest files, ms (median / max):\n")

	if len(t.Files) == 0 {
		_, _ = fmt.Fprintln(w, none)
	}

	for _, f := range t.Files {
		_, _ = fmt.Fprintf(w, "  %-14s environment %-14s collect %-14s tests %-14s %s\n", ran(f.Runs),
			pair(f.EnvMedian, f.EnvMax), pair(f.CollectMedian, f.CollectMax), pair(f.TestsMedian, f.TestsMax), f.File)
	}
}

// ChecksRun is `patrol checks run`, the default of `patrol checks`.
type ChecksRun struct{}

// Run runs every configured check.
func (c *ChecksRun) Run(k *Ctx) error {
	a, err := k.App()
	if err != nil {
		return err
	}

	failed := a.Checks.Failed(k.Context, "")
	for _, r := range failed {
		fmt.Printf("FAIL %s: %s\n", r.Name, r.Output)
	}

	if len(failed) > 0 {
		return exitError{errors.New("checks failed"), 1}
	}

	fmt.Printf("ok   %d checks\n", len(*a.Checks))

	return nil
}

// SidebarCmd is `patrol sidebar`.
type SidebarCmd struct {
	Install SidebarInstall `cmd:"" help:"writes cmux/patrol.js with this checkout's path to ~/.config/cmux/sidebars/patrol.js, replacing a link to it or patrol's copy, any other file only with --force; patrol run refreshes that copy"`
	Demo    SidebarDemo    `cmd:"" help:"renders the sidebar on cmux/demo.js's fake cmux and board to _work/cmux/patrol-demo.js, linked from ~/.config/cmux/sidebars; open it with cmux sidebar open patrol-demo"`
	Shot    SidebarShot    `cmd:"" help:"saves DIR/sidebar-demo.png (the fixture) and DIR/sidebar-live.png (the live board) and prints their paths: still pictures in which no click acts, drawn by patrol-demo opened as a pane and closed again; the selected sidebar stays"`
}

// SidebarDemo is `sidebar demo`.
type SidebarDemo struct{}

// Run renders the demo sidebar and links it once.
func (c *SidebarDemo) Run(k *Ctx) error {
	work, err := workDir(k.Root, k.Parser)
	if err != nil {
		return err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}

	out := filepath.Join(work, "cmux", "patrol-demo.js")

	linked, err := cmux.InstallDemo(home, k.Root, out)
	if err != nil {
		return err
	}

	if linked {
		fmt.Println("linked", cmux.DemoSidebarPath(home), "→", out)
	}

	fmt.Println("rendered", out, "· open it with: cmux sidebar open patrol-demo")

	return nil
}

// SidebarShot is `sidebar shot`.
type SidebarShot struct {
	Which string `arg:"" enum:"demo" help:"the sidebar to shoot: the demo sidebar, rendered from cmux/demo.js"`
	Out   string `required:"" help:"directory under _work/ for sidebar-demo.png and sidebar-live.png; a retake overwrites them"`
	From  string `help:"checkout whose cmux/*.js is evaluated outside cmux, the root or a worktree under _work/issues/lanes/; default the root"`
}

// Run shoots the fixture and live scenes as still replays and renders the root's own demo afterwards.
func (c *SidebarShot) Run(k *Ctx) (err error) {
	work, err := workDir(k.Root, k.Parser)
	if err != nil {
		return err
	}

	out, from, err := shotDirs(k.Root, work, c.Out, c.From)
	if err != nil {
		return exitError{err, exitUsage}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}

	runtimePath, err := cmux.SidebarRuntimePath()
	if err != nil {
		return err
	}

	runtime, err := os.ReadFile(runtimePath)
	if err != nil {
		return fmt.Errorf("cmux sidebar runtime: %w", err)
	}

	replay := filepath.Join(work, "cmux", "patrol-demo.js")

	defer func() {
		_, rerr := cmux.InstallDemo(home, k.Root, replay)
		err = errors.Join(err, rerr)
	}()

	shots, err := cmux.ShootSidebars(k.Context, &cmux.ShotSpec{Home: home, Root: k.Root, From: from, Out: out, Replay: replay, Runtime: runtime})
	if shots.Demo != "" {
		fmt.Println(shots.Demo)
	}

	marked := stepLook(k).note(k.Context, err)
	if failed := errors.Join(err, marked); failed != nil {
		return failed
	}

	if shots.Live != "" {
		fmt.Println(shots.Live)
	} else {
		fmt.Println("no live shot:", shots.NoLive)
	}

	return nil
}

var errShotDir = errors.New("sidebar shot")

// shotDirs is --out and --from resolved: out lies under work, from is root or a worktree directly under work's issues/lanes.
func shotDirs(root, work, out, from string) (outDir, src string, err error) {
	outDir, ok := underWork(work, out)
	if !ok {
		return "", "", fmt.Errorf("%w: --out %s is outside %s", errShotDir, out, work)
	}

	if from == "" {
		from = root
	}

	src = resolvePath(from)
	if src == resolvePath(root) {
		return outDir, src, nil
	}

	lanes := resolvePath(filepath.Join(work, "issues", "lanes"))
	if rel, rerr := filepath.Rel(lanes, src); rerr != nil || rel == "." || !filepath.IsLocal(rel) || strings.Contains(rel, string(filepath.Separator)) {
		return "", "", fmt.Errorf("%w: --from %s is neither the root nor a worktree under %s", errShotDir, from, lanes)
	}

	return outDir, src, nil
}

// underWork is out resolved, and whether it lies under work.
func underWork(work, out string) (resolved string, ok bool) {
	resolved = resolvePath(out)
	rel, err := filepath.Rel(resolvePath(work), resolved)

	return resolved, err == nil && filepath.IsLocal(rel)
}

// resolvePath is p absolute with the links of its existing part followed.
func resolvePath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}

	for rest := ""; ; {
		if linked, rerr := filepath.EvalSymlinks(abs); rerr == nil {
			return filepath.Join(linked, rest)
		}

		parent := filepath.Dir(abs)
		if parent == abs {
			return filepath.Join(abs, rest)
		}

		rest, abs = filepath.Join(filepath.Base(abs), rest), parent
	}
}

// SidebarInstall is `sidebar install`, for the user's own session.
type SidebarInstall struct {
	Force bool `help:"replace any other file"`
}

// Run installs the sidebar.
func (c *SidebarInstall) Run(k *Ctx) error {
	if err := tasks.CheckWorkScope(os.Getenv(session.Env), ""); err != nil {
		return exitError{err, exitUsage}
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("home: %w", err)
	}

	changed, err := cmux.InstallSidebar(home, a.Paths.Root, c.Force)
	if err != nil {
		return err
	}

	if changed {
		fmt.Println("installed", cmux.SidebarPath(home))
	} else {
		fmt.Println("up to date", cmux.SidebarPath(home))
	}

	return nil
}

// claudeArgs is the claude command line for the user's own session at root: patrol's sandbox settings, unlocked, then extra.
func claudeArgs(root string, extra []string) ([]string, error) {
	settings, err := sandboxset.Unlocked(root)
	if err != nil {
		return nil, err
	}

	return claude.User(settings, extra), nil
}

// setConfigDir points claude at dir, its default when dir is empty, as a patrol-launched session's script does.
func setConfigDir(dir string) error {
	var err error
	if dir == "" {
		err = os.Unsetenv(configDirEnv)
	} else {
		err = os.Setenv(configDirEnv, dir)
	}

	if err != nil {
		return fmt.Errorf("set %s: %w", configDirEnv, err)
	}

	return nil
}

// claudeCmd replaces patrol with claude in root, given the sandbox settings of patrol-launched sessions.
func claudeCmd(root, configDir string, extra []string) error {
	if os.Getenv(session.Env) != "" || !isTerminal(os.Stdin) {
		return exitError{errors.New("claude starts from a terminal of your own, outside any session"), 2}
	}

	argv, err := claudeArgs(root, extra)
	if err != nil {
		return err
	}

	bin, err := exec.LookPath(argv[0])
	if err != nil {
		return fmt.Errorf("find claude: %w", err)
	}

	if err := os.Chdir(root); err != nil {
		return fmt.Errorf("enter root: %w", err)
	}

	if err := os.Setenv(launcherEnv, "1"); err != nil {
		return fmt.Errorf("set %s: %w", launcherEnv, err)
	}

	if err := setConfigDir(configDir); err != nil {
		return err
	}

	return fmt.Errorf("exec claude: %w", syscall.Exec(bin, argv, os.Environ()))
}
