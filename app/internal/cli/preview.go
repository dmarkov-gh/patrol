package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"patrol/internal/app"
	"patrol/internal/config"
	"patrol/internal/features"
	"patrol/internal/paths"
	"patrol/internal/patrol"
	"patrol/internal/preview"
	"patrol/internal/roles"
	"patrol/internal/roster"
	"patrol/internal/session"
	"patrol/internal/vitals"
	"patrol/internal/web"
)

// PreviewCmd is `patrol preview`: the page on a fixture board with stubbed actions, at the page port + 1, + 3 beside.
type PreviewCmd struct {
	Serve PreviewServe `cmd:"" default:"withargs" help:"serves the page with a fixture board and stubbed actions on the page port + 1, + 3 with --beside, for 30 minutes"`
	Stop  PreviewStop  `cmd:"" help:"ends main's preview on the page port + 1; --beside the one on + 3, --beside-dump on + 36"`
	Dump  PreviewDump  `cmd:"" help:"has the running patrol dump the live board to FILE under the work dir, default issues/dump.json"`
	Diff  PreviewDiff  `cmd:"" help:"compares the DOM of two pages route by route, live captions, the update count and ages masked; details go to a report file, stdout lists only differs, failed, the total and the report's path"`

	Shift PreviewShift `cmd:"" help:"reads the boxes of the blocks of each ROUTE of one page (the section[id] panels, or on a page with none the elements with an id inside main) once the page's data has loaded and again once it settled, and lists those that moved or resized by more than a pixel; exit 1 on any or on a route not read; click-only states and two origins are not covered; needs a Bash timeout of 600000"`

	SelfDiff PreviewSelfDiff `cmd:"" name:"selfdiff" help:"serves the fixtures on a free loopback port and runs diff with that page as both BEFORE and AFTER; needs a Bash timeout of 600000"`

	SelfShift PreviewSelfShift `cmd:"" name:"selfshift" help:"serves the fixtures on a free loopback port and runs shift on each ROUTE of that page, with none on the built-in list; needs a Bash timeout of 600000"`
}

// PreviewDump is `preview dump`.
type PreviewDump struct {
	Out string `arg:"" optional:"" placeholder:"FILE" help:"absolute .json path under the work dir"`
}

const (
	dumpWait = 30 * time.Second
	dumpPoll = 200 * time.Millisecond
)

// Run has the running patrol write the dump through its inbox and prints the file once it is newer than before.
func (c *PreviewDump) Run(k *Ctx) error {
	work, err := workDir(k.Root, k.Parser)
	if err != nil {
		return err
	}

	path := c.Out
	if path == "" {
		path = filepath.Join(work, "issues", "dump.json")
	} else if path, err = filepath.Abs(path); err != nil {
		return fmt.Errorf("preview dump: %w", err)
	}

	var before time.Time
	if st, serr := os.Stat(path); serr == nil {
		before = st.ModTime()
	}

	if serr := patrol.Send("dump " + path); serr != nil {
		return serr
	}

	if aerr := awaitDump(k.Context, path, before, dumpWait, dumpPoll); aerr != nil {
		return aerr
	}

	fmt.Println(path)

	return nil
}

var errNoDump = errors.New("preview dump: patrol wrote no dump")

// awaitDump waits until path holds a file written after before.
func awaitDump(ctx context.Context, path string, before time.Time, wait, poll time.Duration) error {
	deadline := time.NewTimer(wait)
	defer deadline.Stop()

	tick := time.NewTicker(poll)
	defer tick.Stop()

	for {
		if st, err := os.Stat(path); err == nil && st.ModTime().After(before) {
			return nil
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("preview dump: %w", context.Cause(ctx))
		case <-deadline.C:
			return fmt.Errorf("%w to %s in %s; is patrol running?", errNoDump, path, wait)
		case <-tick.C:
		}
	}
}

// PreviewServe is `preview`.
type PreviewServe struct {
	Keep   bool          `help:"serve until stopped"`
	For    time.Duration `default:"30m" placeholder:"D" help:"serve that long"`
	Beside bool          `help:"serve on the page port + 3, next to main's preview; with --dump on + 36"`
	Dump   string        `placeholder:"FILE" help:"serve this dump of the live board instead of the fixtures"`
	Addr   string        `arg:"" optional:"" help:"address to serve on instead of the page port + 1"`
}

// Run serves the page on fixtures or a dump, with its actions logged to stderr.
func (c *PreviewServe) Run(k *Ctx) error {
	if !hasFixtures {
		return runInFixtureBin(k.Root)
	}

	if c.For <= 0 {
		return fmt.Errorf("%w: --for needs a positive duration", errUsage)
	}

	page, err := pageAddr(k.Parser)
	if err != nil {
		return err
	}

	addr, life := c.target(page)

	view, desk, err := c.data()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(k.Context, syscall.SIGTERM)
	defer stop()

	release, err := holdMainPreview(ctx, k.Root, k.Parser, c)
	if err != nil {
		return err
	}
	defer release()

	key, shown, err := c.key()
	if err != nil {
		return err
	}

	cfg := &web.Config{Addr: addr, Open: true, Key: key, Page: k.Page}
	if file := os.Getenv(preview.PreviewEpochEnv); file != "" {
		cfg.Epoch = func() string { return preview.ReadPreviewEpoch(file) }
	}

	srv, err := previewServer(k.Root, cfg, view, desk)
	if err != nil {
		return err
	}

	srv.OnReady(func() { fmt.Println(srv.DashboardURL() + shown) })

	run := ctx

	if life > 0 {
		var cancel context.CancelFunc

		run, cancel = context.WithTimeout(ctx, life)
		defer cancel()
	}

	err = srv.Run(run)
	fmt.Fprintln(os.Stderr, preview.PreviewEnded+whyEnded(k.Context, ctx, life, err))

	return err
}

// whyEnded says what ended a served preview: parent is done on an interrupt, term also on SIGTERM.
func whyEnded(parent, term context.Context, life time.Duration, err error) string {
	switch {
	case err != nil:
		return err.Error()
	case parent.Err() != nil:
		return "interrupted"
	case term.Err() != nil:
		return "stopped by SIGTERM"
	default:
		return "--for " + life.String() + " elapsed"
	}
}

// previewServer is the page over view and desk, its actions logged to stderr.
func previewServer(root string, cfg *web.Config, view func() web.Dashboard, desk web.Desk) (*web.Server, error) {
	man, err := app.NewManifest()
	if err != nil {
		return nil, err
	}

	cfg.Manifest, cfg.Isolate = man, true

	tb, err := roles.New(man)
	if err != nil {
		return nil, err
	}

	cfg.Roles = tb

	srv, err := web.New(cfg, nil)
	if err != nil {
		return nil, err
	}

	srv.OnDashboard(func(web.Want) web.Dashboard { return view() },
		func(cmd, arg, id string) { fmt.Fprintln(os.Stderr, "preview:", id, cmd, arg) })

	cmds, secs, conf, err := previewModules(desk)
	if err != nil {
		return nil, err
	}

	srv.SetModules(cmds, secs)
	srv.OnDesk(desk)
	onSources(srv, desk)
	srv.OnFeatureSessions(noSessions{})
	srv.OnTeam(root, roster.Team(root, session.NewModels().WithRoles(tb), patrol.NewConfig(man).Areas))
	srv.OnConfig(conf)

	return srv, nil
}

// noSessions is a preview's feature sessions: none ran.
type noSessions struct{}

func (noSessions) Ended(context.Context, string) ([]web.EndedRow, error) {
	return []web.EndedRow{}, nil
}

// previewModules are fixtureModules with their sections as desk serves them.
func previewModules(desk web.Desk) ([]features.Command, []features.BoardSection, *web.ConfigView, error) {
	cmds, secs, conf, err := fixtureModules()
	if err != nil {
		return nil, nil, nil, err
	}

	return cmds, web.DeskSections(desk, secs), conf, nil
}

// runtimeDesk is a desk holding a Reading for the runtime route.
type runtimeDesk interface {
	Runtime(ctx context.Context) vitals.Reading
	RuntimeHistory() vitals.Day
}

// onSources serves the bus pages, the runtime, capture, journal and agent memory routes from desk when it holds them.
func onSources(srv *web.Server, desk web.Desk) {
	if d, ok := desk.(web.AgentMemory); ok {
		srv.OnMemory(d)
	}

	if d, ok := desk.(runtimeDesk); ok {
		srv.OnRuntime(d.Runtime)
		srv.OnRuntimeHistory(d.RuntimeHistory)
	}

	if d, ok := desk.(web.Profiles); ok {
		srv.OnProfiles(d)
	}

	if d, ok := desk.(web.Deliveries); ok {
		srv.OnDeliveries(d)
	}

	if d, ok := desk.(web.Subscriptions); ok {
		srv.OnSubscriptions(d)
	}

	if d, ok := desk.(web.Records); ok {
		srv.OnRecords(d)
	}

	if d, ok := desk.(web.Tables); ok {
		srv.OnTables(d)
	}

	if d, ok := desk.(web.JournalSource); ok {
		srv.OnReadJournal(d.ReadJournal())
	}

	onRunLogs(srv, desk)
}

// onRunLogs serves the job-runs, check-runs, calls and plans routes from desk when it holds them.
func onRunLogs(srv *web.Server, desk web.Desk) {
	if d, ok := desk.(web.Calls); ok {
		srv.OnCalls(d)
	}

	if d, ok := desk.(web.Plans); ok {
		srv.OnPlans(d)
	}

	if d, ok := desk.(web.JobRuns); ok {
		srv.OnJobRuns(d)
	}

	if d, ok := desk.(web.CheckRuns); ok {
		srv.OnCheckRuns(d)
	}
}

const previewKeyBytes = 16

// key is the dump page's key and the query that prints it: empty for a key from the environment, which stays out of the log.
func (c *PreviewServe) key() (key, shown string, err error) {
	if c.Dump == "" {
		return "", "", nil
	}

	if key = os.Getenv(preview.PreviewKeyEnv); key != "" {
		return key, "", nil
	}

	raw := make([]byte, previewKeyBytes)
	if _, err = rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("preview key: %w", err)
	}

	key = hex.EncodeToString(raw)

	return key, "?k=" + key, nil
}

// data is the board and desk to serve: the dump's, which fails when this build's types do not read it, else the fixtures.
func (c *PreviewServe) data() (func() web.Dashboard, web.Desk, error) {
	if c.Dump == "" {
		return fixtureBoard()
	}

	d, err := web.ReadDump(c.Dump)
	if err != nil {
		return nil, nil, fmt.Errorf("preview: dump %s %s: %w", c.Dump, preview.DumpUnfit, err)
	}

	return dumpBoard(d)
}

// target is the address, the page port plus one by default, and the life; 0 is no limit.
func (c *PreviewServe) target(page string) (addr string, life time.Duration) {
	addr, life = web.Offset(page, web.PreviewPort), c.For
	if c.Beside {
		addr = web.Offset(page, web.MainPreviewPort)
		if c.Dump != "" {
			addr = web.Offset(page, web.MainDumpPort)
		}
	}

	if c.Addr != "" {
		addr = c.Addr
	}

	if c.Keep {
		life = 0
	}

	return addr, life
}

// PreviewStop is `preview stop`.
type PreviewStop struct {
	Beside     bool `help:"stop the one on the page port + 3"`
	BesideDump bool `help:"stop the one on the page port + 36"`
}

// Run ends the preview.
func (c *PreviewStop) Run(k *Ctx) error {
	stop := preview.StopPreview

	switch {
	case c.BesideDump:
		stop = preview.StopBesideDump
	case c.Beside:
		stop = preview.StopBeside
	}

	work, err := workDir(k.Root, k.Parser)
	if err != nil {
		return err
	}

	return stop(k.Context, work, os.Stderr)
}

// holdMainPreview takes the preview slot for a preview without ADDR: beside's with --beside, beside dump's with --dump too.
func holdMainPreview(
	ctx context.Context, root string, parser func() (*config.YAML, error), s *PreviewServe,
) (func(), error) {
	if s.Addr != "" {
		return func() {}, nil
	}

	work, err := workDir(root, parser)
	if err != nil {
		return nil, err
	}

	return holdIn(ctx, work, s)
}

// holdIn takes the slot of s in work.
func holdIn(ctx context.Context, work string, s *PreviewServe) (func(), error) {
	hold := preview.HoldPreview

	switch {
	case s.Beside && s.Dump != "":
		hold = preview.HoldBesideDump
	case s.Beside:
		hold = preview.HoldBeside
	}

	return hold(ctx, work, "main", os.Stderr)
}

// workDir is the configured work dir of the site.
func workDir(root string, parser func() (*config.YAML, error)) (string, error) {
	p, err := parser()
	if err != nil {
		return "", err
	}

	pc, err := config.ReadOptional(p, "app:paths", paths.DefaultConfig())
	if err != nil {
		return "", err
	}

	ps, err := paths.New(paths.Root(root), pc)
	if err != nil {
		return "", err
	}

	return ps.Work, nil
}

// pageAddr is the configured address of patrol's page.
func pageAddr(parser func() (*config.YAML, error)) (string, error) {
	p, err := parser()
	if err != nil {
		return "", err
	}

	man, err := app.NewManifest()
	if err != nil {
		return "", err
	}

	wc, err := patrol.ReadWeb(man, p)
	if err != nil {
		return "", err
	}

	return wc.Address()
}
