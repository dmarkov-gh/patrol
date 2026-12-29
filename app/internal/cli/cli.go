// Package cli is patrol's command line: a kong command tree whose commands build only the parts of patrol they use.
package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alecthomas/kong"

	"patrol/internal/app"
	lanes "patrol/internal/checkout/lane"
	"patrol/internal/cmux"
	"patrol/internal/config"
	"patrol/internal/logs"
	"patrol/internal/patrol"
	"patrol/internal/proc"
	"patrol/internal/session"
	"patrol/internal/sock"
	"patrol/internal/tracker"
	"patrol/internal/version"
)

// exitUsage is the exit code of a usage error, and hookBlock the one Claude Code blocks a tool call on.
const (
	exitUsage = 2
	hookBlock = 2
)

var errUsage = lanes.ErrUsage

// cmdRun is the loop's command, which no tip names.
const cmdRun = "run"

// exitError makes the process exit with code after printing err.
type exitError struct {
	err  error
	code int
}

func (e exitError) Error() string { return e.err.Error() }

func (e exitError) Unwrap() error { return e.err }

// Ctx is what every command's Run gets: the process context and the parts of patrol, built on first use.
type Ctx struct {
	Context context.Context //nolint:containedctx // one per process, bound to every Run
	Root    string
	Parser  func() (*config.YAML, error)
	// Tips are the help lines of the visible leaf commands, which the members' decks draw a tip from.
	Tips []string
	// Page is the built page the server serves.
	Page fs.FS

	app  *app.App
	as   *caller   // nil: the process's
	term *terminal // nil: the process's
	// hostTemp replaces proc.UseHostTemp; nil: proc.UseHostTemp.
	hostTemp func(context.Context) error
	// auth is the Jira auth a reload handed over, which the app's client starts with.
	auth string
	// log is the Logger the app writes to; nil: the app's own, on os.Stderr.
	log *logs.Logger
	// jiraSocket, dbSocket and runtimeSocket are the running patrol's sockets; nil: patrol.JiraSocket, patrol.DBSocket and
	// patrol.RuntimeSocket.
	jiraSocket, dbSocket, runtimeSocket func() (string, error)
	// acts carries out an agent chat's answer; nil: the running patrol over patrol.ActSocket.
	acts func(context.Context, *patrol.ActRequest) (patrol.ActReply, error)
	// views mints a chat's page view URL; nil: the running patrol over patrol.ViewSocket.
	views func(context.Context, *patrol.ViewRequest) (patrol.ViewReply, error)
	// wire reaches the Jira and db sockets.
	wire sock.Wire
}

// caller is who runs a command and from where; an empty dir is the process cwd, checks the item whose checks step
// patrol runs, 0 for none.
type caller struct {
	session, dir string
	checks       int64
}

// key names the caller to the long builds it joins: its session, else its checks step.
func (c caller) key() string {
	if c.checks != 0 {
		return fmt.Sprintf("checks:%d", c.checks)
	}

	return c.session
}

// App builds every part of patrol once; hooks that need less open only what they use.
func (c *Ctx) App() (*app.App, error) { return c.build(app.New) }

// Loop is App for `run`, the one process that migrates the database: it builds on a database behind this build.
func (c *Ctx) Loop() (*app.App, error) { return c.build(app.NewLoop) }

// Close closes what App built.
func (c *Ctx) Close() error {
	if c.app == nil {
		return nil
	}

	return c.app.Close(context.WithoutCancel(c.Context))
}

func (c *Ctx) build(
	newApp func(context.Context, string, config.Parser, fs.FS, ...app.Option) (*app.App, error),
) (*app.App, error) {
	if c.app != nil {
		return c.app, nil
	}

	cfg, err := c.Parser()
	if err != nil {
		return nil, err
	}

	a, err := newApp(c.Context, c.Root, cfg, c.Page, app.WithAuth(c.auth), app.WithLog(c.log))
	if err != nil {
		return nil, fmt.Errorf("start app: %w", err)
	}

	a.Patrol.SetCommandCheck(commandCheck(c.Root))
	a.Patrol.SetCommandRefusal(commandRefusal(a.Roles, a.Paths.Root))
	a.Patrol.SetCommandAgentRun(commandAgentRun(a.Roles, a.Paths.Root))

	c.app = a

	return a, nil
}

func (c *Ctx) useHostTemp(ctx context.Context) error {
	if c.hostTemp != nil {
		return c.hostTemp(ctx)
	}

	return proc.UseHostTemp(ctx)
}

// useHostEnv points the process at the per-user temp dir and the checks caches before it runs worktree code.
func (c *Ctx) useHostEnv(ctx context.Context) error {
	if err := c.useHostTemp(ctx); err != nil {
		return err
	}

	return proc.UseHostCaches(proc.ChecksCaches)
}

func (c *Ctx) caller() caller {
	if c.as != nil {
		return *c.as
	}

	return caller{session: os.Getenv(session.Env)}
}

// CLI is the command tree.
type CLI struct {
	Config string `short:"c" placeholder:"CONFIG" help:"config file (default: the site's config.yml)"`

	Run         RunCmd         `cmd:"" help:"publishes tasks, reviews and MRs to the sidebar and runs its commands; cmux only"`
	Claude      ClaudeCmd      `cmd:"" help:"starts claude in the root with patrol's sandbox settings; your own terminal only"`
	Send        SendCmd        `cmd:"" help:"hands the running patrol a sidebar command (start KEY, chat, reload…) from outside cmux"`
	Task        TaskCmd        `cmd:"" help:"a task: its card, planner, stage and sessions"`
	Flow        FlowCmd        `cmd:"" help:"the task lifecycle: every stage, its actor and what ends it, then each item kind's route"`
	Version     VersionCmd     `cmd:"" help:"the build: commit and time, · for uncommitted changes, and whether main has app/ commits it lacks"`
	Preview     PreviewCmd     `cmd:"" help:"serves the page with a fixture board and stubbed actions"`
	Epic        EpicCmd        `cmd:"" help:"an epic card"`
	Work        WorkCmd        `cmd:"" help:"the card files in _work"`
	Cmux        CmuxCmd        `cmd:"" help:"prints one allowlisted read-only cmux reply"`
	Page        PageCmd        `cmd:"" help:"patrol's page for the chat of an agent with the area role"`
	Local       LocalCmd       `cmd:"" help:"the unpublished local/ repo"`
	Worktree    WorktreeCmd    `cmd:"" help:"a task's worktree rows"`
	Repos       ReposCmd       `cmd:"" help:"the repos under the repos dir: list and get print what local/repositories.yaml says; show fetches origin and reads a file or directory at a ref, leaving the checkout's HEAD, branches, index and working tree alone"`
	ReposSync   ReposSyncCmd   `cmd:"" write:"" name:"repos-sync" help:"fetches every checkout under the repos dir and fast-forwards the clean ones on their default branch, then starts each moved checkout's repositories.repos.REPO.worktree.refresh commands in the background; prints only what it could not sync; a REPO may be a unique path suffix"`
	Check       CheckCmd       `cmd:"" help:"validates cards against the layout and git"`
	Ship        ShipCmd        `cmd:"" help:"ships a task's branch"`
	Review      ReviewCmd      `cmd:"" help:"MR reviews"`
	Rollout     RolloutCmd     `cmd:"" help:"deploys patrol checks or checked lately"`
	Make        MakeCmd        `cmd:"" help:"make TARGET of tasks.make.targets on a vetted copy of a task's worktree W (a part step: its own, from inside it)"`
	MakeLong    MakeLongCmd    `cmd:"" name:"make-long" hidden:"" help:"runs a detached tasks.make.long build or checks profile, vitest or lint run; started by patrol make, patrol checks profile, patrol checks vitest or patrol checks lint"`
	Devkube     DevkubeCmd     `cmd:"" help:"the host steps of the /devkube skill for a part's test"`
	MR          MRCmd          `cmd:"" name:"mr" help:"a task's MRs"`
	Jira        JiraCmd        `cmd:"" help:"reads your Jira issues of the project, read-only; exit 3: not your issue"`
	DB          DBCmd          `cmd:"" name:"db" help:"runs one read-only SQL query on a target of the db section, through the running patrol, and prints its rows as COPY's text does, \\N for NULL; db list shows the running and last queries and db cancel ID stops a running one; the call and its cost are journaled; patrol limits writes, not reads: only a database role keeps a column with secrets from being read"`
	Runtime     RuntimeCmd     `cmd:"" help:"what the running patrol does under the hood: goroutines, database pools, memory, busy jobs and the open writer hold; read-only"`
	Tasks       TasksCmd       `cmd:"" help:"prints the task list; jira refreshes the cached issues first"`
	Area        AreaCmd        `cmd:"" help:"the agents with the area role: each one's scope, topics and the jobs that watch it"`
	Agent       AgentCmd       `cmd:"" help:"talk to an agent in a chat"`
	Job         JobCmd         `cmd:"" help:"the job scripts of the agents"`
	Record      RecordCmd      `cmd:"" help:"reads patrol.db, read-only: tables, one row with the rows that reference it, a table's newest rows; --json for each"`
	Ask         AskCmd         `cmd:"" help:"asks expert AGENT one question, read-only and recorded on the caller's issue, task or review; run it with the Bash timeout at 600000"`
	Stats       StatsCmd       `cmd:"" help:"what the claudes patrol launched took: launches, tokens, active minutes and whom they called, by kind, task, model or session"`
	StatsStored StatsStoredCmd `cmd:"" name:"stats-stored" help:"prints what stats prints from the stored rows and writes nothing to patrol.db"`
	Say         SayCmd         `cmd:"" write:"" help:"messages session NAME (KEY, chat-…, rollout:…): at once while it runs, else when it next starts"`
	Reply       ReplyCmd       `cmd:"" write:"" help:"answers, refuses, forwards or closes a message this session read: ID, then TEXT or -f FILE, --refuse WHY, --forward NAME or --close WHY"`
	Chat        ChatCmd        `cmd:"" help:"run inside a chat"`
	Research    ResearchCmd    `cmd:"" help:"a research report"`
	Session     SessionCmd     `cmd:"" help:"a session reports its own state"`
	Hook        HookCmd        `cmd:"" help:"Claude Code hooks of patrol sessions; bash and browser are the PreToolUse policies of every session here"`
	Log         LogCmd         `cmd:"" help:"the lines of patrol.log and its rotated copies, newest last; filter by --level, --since, --item, --task, --key, --step, --grep, --limit; --json for the raw objects"`
	Audit       AuditCmd       `cmd:"" help:"the last N Bash calls the policy refused; all, every judged call and every finished MCP call; allow, the allowed; --session NAME or --item ID, one session's or item's calls; --agent, --kind, --target, --status and --text search all calls, not only refusals"`
	Calls       CallsCmd       `cmd:"" help:"searches the Bash calls in step logs and in the logs of agents' headless runs (checks run there; such a call shows its run session name) by command text. Not found: step logs of an item closed longer ago than step_log_keep (cut); agent run logs past the retention of their disk class (removed); calls made before a resume in a resumed run (the resume overwrites its log); agent chat runs, which write no such log; the commands patrol runs itself in a checks step, which are no Bash calls of a log"`
	Issue       IssueCmd       `cmd:"" help:"the steward's issues with this repo itself"`
	Part        PartCmd        `cmd:"" help:"a task's parts: show, comment, retry"`
	Item        ItemCmd        `cmd:"" help:"answers an ask, resumes an item waiting for the user, any kind"`
	Instruction InstructionCmd `cmd:"" help:"instructions, each for the readers of its target"`
	Security    SecurityCmd    `cmd:"" help:"runs the security checks and stores them; exit 1 when one that is not the user's own files fails; to read the stored results use security-stored"`

	SecurityStored SecurityStoredCmd `cmd:"" name:"security-stored" help:"prints the stored results of security and when they ran; runs no check and writes nothing"`
	Checks         ChecksCmd         `cmd:"" help:"runs every checks check and prints each that fails (exit 1 when one does); times: where the checks steps' time goes"`
	Tests          TestsCmd          `cmd:"" help:"Go tests of an issue worktree: touched lists the new and changed ones per package"`
	Disk           DiskCmd           `cmd:"" help:"the file classes: what patrol and claude leave on disk against their budgets and retention"`
	Machine        MachineCmd        `cmd:"" help:"what loads the Mac: the last samples of CPU, power, temperatures and memory; --top the latest sample's processes with each one's priority, issue or part and step; --since PERIOD the min, median and max of each value; --fsevents DURATION counts the file events of / by tree for that long; --strain --start KEY=VALUE says why lighter settings are due, a small or overloaded Mac, and exits 1; read-only"`
	Source         SourceCmd         `cmd:"" help:"the file and line of the command of each verb, as in the roles file, in the running build; read-only"`
	Cleanup        CleanupCmd        `cmd:"" help:"what each feature keeps that its prune or a drop on request would remove: count, size and keep per class; read-only"`
	Profile        ProfileCmd        `cmd:"" help:"captures of the runtime profiler, taken on a slow board or on the user's capture: pool stats against the previous capture, the top CPU functions and goroutine stacks grouped"`
	Reset          ResetCmd          `cmd:"" help:"a fresh start: what it drops from each class and keeps of the open work, read-only; --go, the user's, has the running patrol drop the history and restart"`
	Sidebar        SidebarCmd        `cmd:"" help:"the cmux sidebar"`
	Steward        StewardCmd        `cmd:"" help:"the steward"`
	Intake         IntakeCmd         `cmd:"" help:"the leaders' intake: steward takes issues, foreman starts tasks, inspector takes reviews; off also holds the next step of every item in work until the page's Continue; on or off is the user's (refused in a session)"`
	Health         HealthCmd         `cmd:"" help:"the standing findings about a leader's board: circles, repeats, idling and figures off the board's usual level"`
	Feature        FeatureCmd        `cmd:"" help:"a feature's needs chain, checks and what holds it down; its switch; check: vet, tests and lint of a local feature"`
	Sdk            SdkCmd            `cmd:"" help:"the patrol/internal symbols a feature uses; read-only"`
	Bundle         BundleCmd         `cmd:"" help:"read-only: the modules the page's entry loads statically, from the last build of DIR"`
	Power          PowerCmd          `cmd:"" help:"a feature's power, docker or kind: with its auto switch on, patrol starts it when something needs it and stops it when idle; on or off, start and stop are the user's (refused in a session)"`
	Kind           KindCmd           `cmd:"" help:"starts or stops the nodes of the kind section's cluster, the argv of a site's kind power (refused in a session)"`
	Conf           ConfigCmd         `cmd:"" name:"config" help:"checks config.yml as this build would load it"`
	Propose        ProposeCmd        `cmd:"" write:"" help:"hands the user a whole new file for a path you may not write: a repo file, local/, config.yml or Claude's config dir, or with --delete the deletion of such a file; it is applied only on the user's tap"`
	Proposal       ProposalCmd       `cmd:"" help:"the files sessions proposed"`
	Prompt         PromptCmd         `cmd:"" help:"prints an agent's first prompt from the checkout's golden with an estimated token count; read-only"`
	LocalTest      LocalTestCmd      `cmd:"" name:"localtest" help:"runs the tests of a local/features/NAME draft (its proposed files over the feature's live dir) on your worktree's code; an issue's code step only; run it with the Bash timeout at 600000"`
	Testoverlap    TestoverlapCmd    `cmd:"" help:"lists the tests of a Go package of your worktree whose coverage another test's covers; an issue's code step only; run it with the Bash timeout at 600000"`

	ReposRefresh ReposRefreshCmd `cmd:"" name:"repos-refresh" hidden:"" help:"runs a checkout's refresh commands; started by repos-sync"`
}

const (
	helpWidth  = 100
	helpIndent = 34
)

// helpPrinter lists the commands under a group one to a line with their arguments; a leaf gets kong's own help.
func helpPrinter(options kong.HelpOptions, ctx *kong.Context) error {
	n := ctx.Selected()
	if n == nil {
		n = ctx.Model.Node
	}

	if len(n.Children) == 0 {
		if err := kong.DefaultHelpPrinter(options, ctx); err != nil {
			return fmt.Errorf("help: %w", err)
		}

		return nil
	}

	w := ctx.Stdout
	if n.Parent == nil {
		fmt.Fprintln(w, "Usage: patrol [-c CONFIG] COMMAND")
	} else {
		fmt.Fprintf(w, "Usage: patrol %s COMMAND\n", nodePath(n))
	}

	fmt.Fprintln(w)

	for _, leaf := range n.Leaves(true) {
		left := "  " + commandLine(leaf)
		help := wrap(leaf.Help, helpWidth-helpIndent)

		if len(left) >= helpIndent-1 {
			fmt.Fprintln(w, left)
			left = ""
		}

		for i, line := range help {
			if i > 0 {
				left = ""
			}

			fmt.Fprintf(w, "%-*s%s\n", helpIndent, left, line)
		}
	}

	fmt.Fprintln(w, "\n`patrol COMMAND --help` describes one command.")

	return nil
}

// commandLine is a command with the flags and arguments it takes, as in "task ask [-f FILE] <key>".
func commandLine(n *kong.Node) string {
	parts := []string{nodePath(n)}

	for p := n; p != nil && p.Type != kong.ApplicationNode; p = p.Parent {
		for _, f := range p.Flags {
			if f.Hidden || f.Name == "help" {
				continue
			}

			flag := "--" + f.Name
			if f.Short != 0 {
				flag = "-" + string(f.Short)
			}

			if !f.IsBool() {
				flag += " " + strings.ToUpper(cmp.Or(f.PlaceHolder, f.Name))
			}

			if !f.Required {
				flag = "[" + flag + "]"
			}

			parts = append(parts, flag)
		}
	}

	for _, arg := range n.Positional {
		parts = append(parts, arg.Summary())
	}

	return strings.Join(parts, " ")
}

// tipsOf lists each visible leaf command under root but `run` as `scripts/patrol PATH — help`, sorted by path.
func tipsOf(root *kong.Node) []string {
	var tips []string

	var walk func(n *kong.Node)

	walk = func(n *kong.Node) {
		for _, c := range n.Children {
			switch {
			case c.Hidden:
			case len(c.Children) > 0:
				walk(c)
			case c.Help != "" && nodePath(c) != cmdRun:
				tips = append(tips, "scripts/patrol "+nodePath(c)+" — "+c.Help)
			}
		}
	}

	walk(root)
	slices.Sort(tips)

	return tips
}

// nodePath is the command words down to n, without aliases.
func nodePath(n *kong.Node) string {
	var words []string

	for p := n; p != nil && p.Type != kong.ApplicationNode; p = p.Parent {
		words = append(words, p.Name)
	}

	slices.Reverse(words)

	return strings.Join(words, " ")
}

// wrap breaks text into lines of at most width runes at spaces.
func wrap(text string, width int) []string {
	var (
		lines []string
		line  string
	)

	for word := range strings.FieldsSeq(text) {
		if line != "" && len(line)+1+len(word) > width {
			lines, line = append(lines, line), ""
		}

		line = strings.TrimSpace(line + " " + word)
	}

	return append(lines, line)
}

// exitPanic carries kong's exit out of its parse.
type exitPanic int

// Main runs the CLI on args, without the program name, and returns the process exit code.
func Main(args []string, page fs.FS) int {
	auth := app.TakeHandover()

	root, err := hqRoot()
	if err != nil {
		return report(err)
	}

	var cli CLI

	k, err := newParser(&cli)
	if err != nil {
		return report(err)
	}

	kctx, code, err := parse(k, args)
	if kctx == nil {
		return usageExit(k, code, err)
	}

	ctx, stop := signal.NotifyContext(proc.With(cmux.With(context.Background(), new(cmux.Client)), proc.NewHost()), os.Interrupt)
	defer stop()

	sessionName := os.Getenv(session.Env)
	if err = sessionConfig(cli.Config, sessionName, kctx.Command()); err != nil {
		return report(err)
	}

	c := &Ctx{Context: ctx, Root: root, Page: page, Parser: config.Load(cmp.Or(cli.Config, config.File(root))), auth: auth}

	c.Tips = tipsOf(k.Model.Node)

	rev, dirty := version.Base()
	if warn := staleGate(ctx, strings.Fields(kctx.Command()), sessionName, root, rev, dirty); warn != "" {
		fmt.Fprintln(os.Stderr, warn)
	}

	kctx.Bind(c, &cli.Steward)

	err = kctx.Run()

	journalCLI(c, kctx, sessionName, args, err)

	return report(errors.Join(err, c.Close()))
}

// newParser is kong over cli; an exit, help included, panics with an exitPanic for parse to catch.
func newParser(cli *CLI) (*kong.Kong, error) {
	k, err := kong.New(cli,
		kong.Name("patrol"),
		kong.Description("Task manager: Jira, worktrees, MRs, pipelines, and the knowledge base."),
		kong.Help(helpPrinter),
		kong.Exit(func(code int) { panic(exitPanic(code)) }),
	)
	if err != nil {
		return nil, fmt.Errorf("command tree: %w", err)
	}

	return k, nil
}

// parse runs kong over args; no context means kong already exited (help) with code, or failed with err.
func parse(k *kong.Kong, args []string) (kctx *kong.Context, code int, err error) {
	bare := len(args) == 0

	defer func() {
		if r := recover(); r != nil {
			p, ok := r.(exitPanic)
			if !ok {
				panic(r)
			}

			kctx, code = nil, int(p)
			if bare {
				code = exitUsage
			}
		}
	}()

	if bare {
		args = []string{"--help"}
		k.Stdout = os.Stderr
	}

	kctx, err = k.Parse(args)

	return kctx, code, err //nolint:wrapcheck // kong's own parse error, shown as is
}

// usageExit prints a parse failure with the help of the command it stopped at; a help request already printed itself.
func usageExit(k *kong.Kong, code int, err error) int {
	if err == nil {
		return cmp.Or(code, 0)
	}

	if pe, ok := errors.AsType[*kong.ParseError](err); ok && pe.Context != nil {
		k.Stdout = os.Stderr

		func() {
			defer func() { _ = recover() }()

			_ = helpPrinter(kong.HelpOptions{}, pe.Context)
		}()

		fmt.Fprintln(os.Stderr)
	}

	fmt.Fprintln(os.Stderr, "patrol:", err)

	return exitUsage
}

// report prints err and returns the exit code it asks for.
func report(err error) int {
	var ec exitError

	switch {
	case err == nil:
		return 0
	case errors.Is(err, errUsage):
		fmt.Fprintln(os.Stderr, "patrol:", err, "(patrol --help lists the commands)")

		return exitUsage
	case errors.As(err, &ec):
		fmt.Fprintln(os.Stderr, "patrol:", ec.err)

		return ec.code
	default:
		fmt.Fprintln(os.Stderr, "patrol:", err)

		return 1
	}
}

// sessionConfig refuses -c inside a session, whose own file could set the gate's lists; `hook bash` only judges a call.
func sessionConfig(conf, sessionName, command string) error {
	if conf == "" || sessionName == "" || command == "hook bash" {
		return nil
	}

	return fmt.Errorf("%w: -c/--config is refused inside a session (%s): patrol reads the site's config", errUsage, sessionName)
}

// staleGate is the stale-build warning a session sees before a command; "" outside a session, in an item step or for
// hook, run, version.
func staleGate(ctx context.Context, args []string, sessionName, root, rev string, dirty bool) string {
	if sessionName == "" || len(args) == 0 || slices.Contains([]string{"hook", cmdRun, "version"}, args[0]) {
		return ""
	}

	if _, step := tracker.ParseStepSession(sessionName); step {
		return ""
	}

	return patrol.StaleWarning(ctx, root, rev, dirty)
}

// hqRoot is the parent of the binary's directory, bin/.
func hqRoot() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("executable: %w", err)
	}

	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return "", fmt.Errorf("executable: %w", err)
	}

	return filepath.Dir(filepath.Dir(exe)), nil
}
