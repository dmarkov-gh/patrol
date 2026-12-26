package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"patrol/internal/app"
	"patrol/internal/config"
	"patrol/internal/featurelist"
	"patrol/internal/fsevents"
	"patrol/internal/machine"
	"patrol/internal/patrol"
	"patrol/internal/proc"
)

const (
	machineShown = 10
	machineTime  = "2006-01-02 15:04:05"
	noSamples    = "no samples yet: patrol run's machine job records them"
	gib          = 1 << 30
	machinePad   = 2
	topTimeout   = 5 * time.Second
	priLegend    = "PRI: 31 default priority (busy and idle); 4 seen under background, 16 busy or 20 idle under utility; other values not measured"
)

// MachineCmd is `patrol machine`.
type MachineCmd struct {
	Top      bool           `help:"the latest sample's processes, most CPU first, with each one's priority and who started it"`
	Since    string         `help:"min, median and max of each value over the samples of a period: a duration (24h) or a time"`
	Fsevents *time.Duration `help:"watch the file events of / for that long and print their counts by tree with fseventsd's CPU time and memory" name:"fsevents" placeholder:"DURATION"`
	Strain   bool           `help:"print why lighter settings are due, a small or an overloaded Mac, and exit 1; nothing and 0 without a reason"`
	Start    []string       `help:"with --strain: a setting a small Mac starts with, unless config.yml writes one of them" placeholder:"KEY=VALUE"`
}

// The samples of strainPeriod over a limit that make an overload: 6h of CPU, 1h of memory or temperature.
const (
	strainPeriod      = 24 * time.Hour
	strainCPUSamples  = 360
	strainHeldSamples = 60
)

var errStrain = errors.New("this Mac needs lighter settings")

// strainLimits are the machine_*_stop limits.
type strainLimits struct{ cpu, swap, pressure, temp int }

type watchFunc func(ctx context.Context, path string, sink func(string, uint32)) error

// fseventsdReading is fseventsd at At; Footprint is nil when top gave none, with FootprintErr why.
type fseventsdReading struct {
	machine.Usage

	At           time.Time
	Footprint    *int64
	FootprintErr error
}

// Run prints the samples, or with --fsevents counts file events.
func (c *MachineCmd) Run(k *Ctx) error {
	if err := c.strainUsage(); err != nil {
		return err
	}

	if c.Fsevents != nil {
		if err := c.fseventsUsage(); err != nil {
			return err
		}

		return c.runFsevents(k)
	}

	cfg, err := k.Parser()
	if err != nil {
		return err
	}

	base, err := app.OpenBase(k.Root, cfg)
	if err != nil {
		return err
	}

	defer base.Close()

	man, err := app.NewManifest()
	if err != nil {
		return err
	}

	site, err := patrol.ReadConfig(cfg, man, featurelist.Declarations()...)
	if err != nil {
		return err
	}

	repo := machine.NewRepository(base.Read)
	if c.Strain {
		return c.strain(k.Context, os.Stdout, repo, cfg, strainLimits{cpu: site.MachineCPUStop, swap: site.MachineSwapStop,
			pressure: site.MachinePressureStop, temp: site.MachineTempStop}, proc.Output)
	}

	return c.run(k.Context, os.Stdout, repo, site.MachineSwapStop)
}

func (c *MachineCmd) strainUsage() error {
	if !c.Strain {
		if len(c.Start) > 0 {
			return fmt.Errorf("%w: --start goes with --strain", errUsage)
		}

		return nil
	}

	if c.Top || c.Since != "" || c.Fsevents != nil {
		return fmt.Errorf("%w: --strain is exclusive with --top, --since and --fsevents", errUsage)
	}

	for _, kv := range c.Start {
		if key, value, ok := strings.Cut(kv, "="); !ok || value == "" || !strings.Contains(key, ".") {
			return fmt.Errorf("%w: --start %q is not FEATURE.KEY=VALUE", errUsage, kv)
		}
	}

	return nil
}

// strain prints a line per reason and fails with one. A job's output that changes wakes its agent, so no line holds a
// changing figure.
func (c *MachineCmd) strain(ctx context.Context, w io.Writer, repo *machine.Repository, cfg config.Parser, lim strainLimits,
	sysctl func(ctx context.Context, name string, args ...string) ([]byte, error),
) error {
	var lines []string

	size, serr := machine.ReadSize(ctx, sysctl)

	switch {
	case serr != nil:
		lines = append(lines, fmt.Sprintf("the cores and RAM of this Mac cannot be read: %v", serr))
	case size.Small():
		written, err := writesAny(cfg, c.Start)
		if err != nil {
			return err
		}

		if !written {
			lines = append(lines, fmt.Sprintf("this Mac is small, %d cores and %d GB of RAM: at the defaults the checks of one "+
				"issue run three heavy commands at once and the linter alone takes up to 8 GB, about 5 GB at checks.memory 4; "+
				"propose in `settings` the starting values %s", size.Cores, size.Memory/gib, strings.Join(c.Start, ", ")))
		}
	}

	over, err := overLimits(ctx, repo, lim, time.Now().Add(-strainPeriod))
	if err != nil {
		return err
	}

	if len(over) > 0 {
		lines = append(lines, "this Mac was over its machine limits for hours of the last 24h: "+strings.Join(over, ", "))
	}

	if len(lines) == 0 {
		return nil
	}

	for _, line := range lines {
		fmt.Fprintln(w, line)
	}

	return exitError{errStrain, 1}
}

// writesAny says config.yml writes one of the dotted keys of the KEY=VALUE list.
func writesAny(cfg config.Parser, list []string) (bool, error) {
	for _, kv := range list {
		key, _, _ := strings.Cut(kv, "=")
		path := strings.Split(key, ".")

		set, err := config.FeatureKeys(cfg, path[0])
		if errors.Is(err, config.ErrNotFound) {
			continue
		}

		if err != nil {
			return false, fmt.Errorf("read %s: %w", path[0], err)
		}

		var node any = set

		found := true

		for _, k := range path[1:] {
			m, _ := node.(map[string]any)
			if node, found = m[k]; !found {
				break
			}
		}

		if found {
			return true, nil
		}
	}

	return false, nil
}

// overLimits names what was over its limit in enough of the samples from the time on.
func overLimits(ctx context.Context, repo *machine.Repository, lim strainLimits, from time.Time) ([]string, error) {
	list, err := repo.Since(ctx, from)
	if err != nil {
		return nil, err
	}

	var cpu, memory, temp int

	for i := range list {
		h := list[i].Host
		// A Mac in Low Power Mode is slowed, which is no overload.
		if h == nil || lowPowerOn(list[i].LowPower) {
			continue
		}

		if share, ok := h.CPUShare(); ok && share > float64(lim.cpu) {
			cpu++
		}

		if h.MemoryOver(lim.swap, lim.pressure) {
			memory++
		}

		if h.TempOver(lim.temp) {
			temp++
		}
	}

	var over []string

	for _, v := range []struct {
		name       string
		have, need int
	}{{"CPU", cpu, strainCPUSamples}, {"memory", memory, strainHeldSamples}, {"temperature", temp, strainHeldSamples}} {
		if v.have >= v.need {
			over = append(over, v.name)
		}
	}

	return over, nil
}

func (c *MachineCmd) fseventsUsage() error {
	if c.Top || c.Since != "" {
		return fmt.Errorf("%w: --fsevents is exclusive with --top and --since", errUsage)
	}

	if *c.Fsevents <= 0 {
		return fmt.Errorf("%w: --fsevents takes a positive duration, not %s", errUsage, *c.Fsevents)
	}

	return nil
}

func (c *MachineCmd) runFsevents(k *Ctx) error {
	// The calling session's TMPDIR is its sandbox's; the checks run under the per-user one.
	if err := k.useHostTemp(k.Context); err != nil {
		return err
	}

	tmp := os.TempDir()

	cache, err := proc.HostCacheRoot()
	if err != nil {
		return err
	}

	a, err := k.App()
	if err != nil {
		return err
	}

	roots := a.Patrol.DiskRoots()
	trees := []fsevents.Tree{
		{Name: "lanes", Dirs: []string{filepath.Join(roots.Work, "issues", "lanes")}},
		{Name: "check TMPDIR (the whole per-user temp dir, other apps too)", Dirs: []string{tmp}, Split: true},
		{Name: "check volume " + proc.ChecksVolume, Dirs: []string{proc.ChecksVolume}, Split: true},
		{Name: "check GOCACHE", Dirs: []string{filepath.Join(cache, string(proc.ChecksCaches))}},
		{Name: ".run", Dirs: []string{roots.Run}},
		{Name: "Claude transcripts", Dirs: roots.Transcripts},
	}

	return c.countEvents(k.Context, os.Stdout, trees, fsevents.Watch, readFseventsd)
}

func readFseventsd(ctx context.Context) (fseventsdReading, error) {
	env := append(proc.Environ("LC_ALL"), "LC_ALL=C")

	out, err := proc.OutputEnv(ctx, env, "ps", machine.FSEventsDArgs()...)
	if err != nil {
		return fseventsdReading{}, err
	}

	r := fseventsdReading{At: time.Now()}
	if r.Usage, err = machine.ParseFSEventsD(out); err != nil {
		return fseventsdReading{}, err
	}

	tctx, cancel := context.WithTimeout(ctx, topTimeout)
	defer cancel()

	var byPID map[int]int64

	if out, err = proc.OutputEnv(tctx, env, "/usr/bin/top", machine.TopArgs()...); err == nil {
		byPID, err = machine.ParseTop(out)
	}

	if size, ok := byPID[r.PID]; ok {
		r.Footprint = &size
	} else if err == nil {
		err = errors.New("top lists no size for it")
	}

	r.FootprintErr = err

	return r, nil
}

func (c *MachineCmd) countEvents(ctx context.Context, w io.Writer, trees []fsevents.Tree, watch watchFunc,
	read func(context.Context) (fseventsdReading, error),
) error {
	tally := fsevents.NewTally(trees)
	before, berr := read(ctx)

	wctx, cancel := context.WithTimeout(ctx, *c.Fsevents)
	defer cancel()

	start := time.Now()
	err := watch(wctx, "/", tally.Add)
	end := time.Now()

	if err != nil {
		return fmt.Errorf("watch file events: %w", err)
	}

	after, aerr := read(ctx)

	n := tally.Counts()
	secs := max(end.Sub(start).Seconds(), 1e-9) //nolint:mnd // no division by zero

	fmt.Fprintf(w, "file events of / from %s to %s: %d, %.1f/s\n", start.Format(machineTime), end.Format(machineTime),
		n.Total, float64(n.Total)/secs)

	share := func(v int64) float64 {
		if n.Total == 0 {
			return 0
		}

		return float64(v) / float64(n.Total) * percent
	}

	tw := tabwriter.NewWriter(w, 0, 0, machinePad, ' ', 0)
	fmt.Fprintln(tw, "TREE\tEVENTS\tSHARE")

	for _, t := range append(n.Trees, fsevents.Count{Name: "rest", Events: n.Rest}) {
		fmt.Fprintf(tw, "%s\t%d\t%.1f%%\n", t.Name, t.Events, share(t.Events))
	}

	for _, s := range []struct {
		title string
		dirs  []fsevents.Count
	}{{"TMPDIR ENTRY", n.SplitDirs}, {"REST DIRECTORY", n.RestDirs}} {
		fmt.Fprintln(tw, s.title+"\tEVENTS\tSHARE")

		for _, d := range s.dirs {
			fmt.Fprintf(tw, "%s\t%d\t%.1f%%\n", d.Name, d.Events, share(d.Events))
		}
	}

	if err = tw.Flush(); err != nil {
		return fmt.Errorf("print the counts: %w", err)
	}

	fmt.Fprintf(w, "lost: must scan subdirs %d, user dropped %d, kernel dropped %d\n", n.MustScanSubDirs, n.UserDropped,
		n.KernelDropped)
	printFseventsd(w, &before, &after, errors.Join(berr, aerr))

	return nil
}

func printFseventsd(w io.Writer, before, after *fseventsdReading, err error) {
	if err != nil {
		fmt.Fprintf(w, "fseventsd CPU and memory cannot be read: %v\n", err)

		return
	}

	if before.PID != after.PID {
		fmt.Fprintf(w, "fseventsd restarted (pid %d, then %d): no CPU time for the window\n", before.PID, after.PID)
	} else {
		used, over := after.CPUTime-before.CPUTime, after.At.Sub(before.At)
		fmt.Fprintf(w, "fseventsd CPU time: %s in %s, %.1f%% of one core\n", used.Round(time.Millisecond),
			over.Round(time.Second), used.Seconds()/max(over.Seconds(), 1e-9)*percent) //nolint:mnd // no division by zero
	}

	for _, r := range []struct {
		when string
		*fseventsdReading
	}{{"start", before}, {"end", after}} {
		footprint := fmt.Sprintf("unreadable: %v", r.FootprintErr)
		if r.Footprint != nil {
			footprint = fmt.Sprintf("%.1f MiB", float64(*r.Footprint)/mib)
		}

		fmt.Fprintf(w, "fseventsd memory at %s: RSS %.1f MiB, footprint %s\n", r.when, float64(r.RSS)/mib, footprint)
	}
}

func (c *MachineCmd) run(ctx context.Context, w io.Writer, repo *machine.Repository, swapStop int) error {
	if c.Since != "" {
		if c.Top {
			return fmt.Errorf("%w: --since and --top are exclusive", errUsage)
		}

		from, err := parseSince(c.Since, time.Now())
		if err != nil {
			return err
		}

		return machineSince(ctx, w, repo, from)
	}

	if c.Top {
		return machineTop(ctx, w, repo, swapStop)
	}

	list, err := repo.Recent(ctx, machineShown)
	if err != nil {
		return err
	}

	if len(list) == 0 {
		fmt.Fprintln(w, noSamples)
	}

	for i := range list {
		fmt.Fprintln(w, list[i].At.Format(machineTime)+"  "+hostLine(list[i].Host)+lowPowerMark(list[i].LowPower))
	}

	return nil
}

func machineSince(ctx context.Context, w io.Writer, repo *machine.Repository, from time.Time) error {
	list, err := repo.Since(ctx, from)
	if err != nil {
		return err
	}

	if len(list) == 0 {
		fmt.Fprintln(w, "no samples since "+from.Format(machineTime))

		return nil
	}

	var (
		rows                  []statRow
		hosts, inMode, unread int
	)

	add := func(name string, v float64) {
		i := slices.IndexFunc(rows, func(r statRow) bool { return r.name == name })
		if i < 0 {
			rows = append(rows, statRow{name: name})
			i = len(rows) - 1
		}

		rows[i].vals = append(rows[i].vals, v)
	}

	for i := range list {
		if h := list[i].Host; h != nil {
			hosts++

			addHost(add, h)
		}

		switch {
		case list[i].LowPower == nil:
			unread++
		case *list[i].LowPower:
			inMode++
		}
	}

	head := fmt.Sprintf("%d samples, %d without a host reading", len(list), len(list)-hosts)
	if inMode > 0 {
		head += fmt.Sprintf(", %d in Low Power Mode", inMode)
	}

	if unread > 0 {
		head += fmt.Sprintf(", %d with the mode unread", unread)
	}

	fmt.Fprintf(w, "%s, %s to %s\n", head, list[0].At.Format(machineTime), list[len(list)-1].At.Format(machineTime))

	if len(rows) == 0 {
		return nil
	}

	tw := tabwriter.NewWriter(w, 0, 0, machinePad, ' ', 0)
	fmt.Fprintln(tw, "VALUE\tMIN\tMEDIAN\tMAX")

	for _, r := range rows {
		slices.Sort(r.vals)

		mid := len(r.vals) / 2 //nolint:mnd // the middle
		med := r.vals[mid]

		if len(r.vals)%2 == 0 {
			med = (r.vals[mid-1] + r.vals[mid]) / 2 //nolint:mnd // mean of the two middle values
		}

		fmt.Fprintf(tw, "%s\t%.1f\t%.1f\t%.1f\n", r.name, r.vals[0], med, r.vals[len(r.vals)-1])
	}

	if err = tw.Flush(); err != nil {
		return fmt.Errorf("print the summary: %w", err)
	}

	return nil
}

type statRow struct {
	name string
	vals []float64
}

func addHost(add func(string, float64), h *machine.Host) {
	add("cpu %", h.CPUUsage*percent)

	for _, t := range h.Tiers {
		add(t.Label+" active %", t.ActiveRatio*percent)
		add(t.Label+" MHz", float64(t.FreqMHz))
	}

	for _, v := range []struct {
		name string
		val  float64
	}{
		{"power W", h.AllPower}, {"power cpu W", h.CPUPower}, {"power gpu W", h.GPUPower}, {"power ane W", h.ANEPower},
		{"power ram W", h.RAMPower}, {"power sys W", h.SysPower}, {"cpu temp avg C", h.CPUTemp}, {"gpu temp C", h.GPUTemp},
		{"ram used GiB", float64(h.RAMUsed) / gib}, {"swap used GiB", float64(h.SwapUsed) / gib},
	} {
		add(v.name, v.val)
	}

	if h.CPUMax > 0 {
		add("cpu temp hottest C", h.Hottest())
	}

	if h.MemPressure != nil {
		add("pressure %", float64(*h.MemPressure))
	}
}

func hostLine(h *machine.Host) string {
	if h == nil {
		return "no host reading: macmon failed"
	}

	var b strings.Builder

	fmt.Fprintf(&b, "cpu %.0f%%", h.CPUUsage*percent)

	for _, t := range h.Tiers {
		fmt.Fprintf(&b, "  %s×%d %.0f%% @%d MHz", t.Label, t.Cores, t.ActiveRatio*percent, t.FreqMHz)
	}

	fmt.Fprintf(&b, "  power %.1f W (cpu %.1f, gpu %.1f, ane %.1f, ram %.1f, sys %.1f)", h.AllPower, h.CPUPower, h.GPUPower,
		h.ANEPower, h.RAMPower, h.SysPower)

	b.WriteString("  temp cpu ")

	if h.CPUMax > 0 {
		fmt.Fprintf(&b, "hottest %.0f°C ", h.Hottest())
	}

	fmt.Fprintf(&b, "avg %.0f°C gpu %.0f°C", h.CPUTemp, h.GPUTemp)
	fmt.Fprintf(&b, "  ram %.1f/%.1f GiB  swap %.1f/%.1f GiB", float64(h.RAMUsed)/gib, float64(h.RAMTotal)/gib,
		float64(h.SwapUsed)/gib, float64(h.SwapTotal)/gib)

	if h.MemPressure != nil {
		fmt.Fprintf(&b, "  pressure %d%%", *h.MemPressure)
	}

	return b.String()
}

func lowPowerOn(on *bool) bool { return on != nil && *on }

// lowPowerMark is what a printed sample says of Low Power Mode, nothing while it is off.
func lowPowerMark(on *bool) string {
	switch {
	case on == nil:
		return "  low power unread"
	case *on:
		return "  low power"
	default:
		return ""
	}
}

func machineTop(ctx context.Context, w io.Writer, repo *machine.Repository, swapStop int) error {
	s, err := repo.Latest(ctx)
	if err != nil {
		return err
	}

	if s == nil {
		fmt.Fprintln(w, noSamples)

		return nil
	}

	fmt.Fprintln(w, "sample of "+s.At.Format(machineTime)+lowPowerMark(s.LowPower))

	fmt.Fprintln(w, priLegend)
	fmt.Fprintf(w, "FOOTPRINT: top's mem; ! above machine_swap_stop, %d GiB\n", swapStop)

	tw := tabwriter.NewWriter(w, 0, 0, machinePad, ' ', 0)
	fmt.Fprintln(tw, "CPU%\tPRI\tFOOTPRINT MiB\tRSS MiB\tELAPSED\tITEM\tSTEP\tSESSION/OWNER\tCOMMAND")

	for i := range s.Procs {
		p := &s.Procs[i]

		item := "-"
		if p.Owner.Item != 0 {
			item = "#" + strconv.FormatInt(p.Owner.Item, 10)
		}

		owner := p.Owner.Session
		if p.Owner.Name != "" && p.Owner.Name != p.Owner.Session {
			owner = strings.TrimSpace(p.Owner.Name + " " + owner)
		}

		pri := "-"
		if p.PRI != 0 {
			pri = strconv.Itoa(p.PRI)
		}

		fmt.Fprintf(tw, "%.1f\t%s\t%s\t%d\t%s\t%s\t%s\t%s\t%s\n", p.CPU, pri, footprintCell(p.Footprint, swapStop), p.RSS/mib,
			time.Duration(p.Elapsed)*time.Second, item, orDash(p.Owner.Step), orDash(owner), p.Command)
	}

	if err = tw.Flush(); err != nil {
		return fmt.Errorf("print the processes: %w", err)
	}

	return nil
}

func footprintCell(f *int64, swapStop int) string {
	if f == nil {
		return "unreadable"
	}

	cell := strconv.FormatInt(*f/mib, 10)
	if *f > int64(swapStop)*gib {
		cell += " !"
	}

	return cell
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}
