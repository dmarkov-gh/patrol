// Package machine is the machine feature: it samples what loads the Mac and who started it.
package machine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"patrol/sdk"
	"patrol/sdk/machine"
	"patrol/sdk/proc"
)

// Name is the machine feature.
const Name = "machine"

const routePatrol = "patrol"

const (
	parentOS = "os"

	classSamples = "machine-samples"

	pageLoad = "load"

	checkCPU     = "cpu"
	checkMemory  = "memory"
	checkThermal = "thermal"

	// samplesToFlip is the samples in a row over a limit that take a check down, or under it that bring it up.
	samplesToFlip = 3
	percent       = 100
	gib           = 1 << 30

	toolTop    = "/usr/bin/top"
	topTimeout = 3 * time.Second
)

// checkNames are the feature's ready checks.
func checkNames() []string { return []string{checkCPU, checkMemory, checkThermal} }

func checkRows() map[string]sdk.Check {
	rows := map[string]sdk.Check{}

	for _, name := range checkNames() {
		rows[name] = sdk.Check{Type: sdk.CheckTypeJob, FailAfter: samplesToFlip, PassAfter: samplesToFlip}
	}

	return rows
}

// Row is the feature's built-in row.
func Row() sdk.Entry {
	const order = 15

	return sdk.Entry{
		Caps:      []sdk.Capability{sdk.CapStoreOwn},
		Order:     order,
		Parent:    parentOS,
		What:      "What loads the Mac: CPU, power, temperatures, memory and the heaviest processes with who started them",
		Icon:      sdk.IconActivity,
		Pages:     []string{pageLoad},
		Ready:     checkNames(),
		Checks:    checkNames(),
		CheckRows: checkRows(),
		Settings: []string{"machine_cpu_stop", "machine_swap_stop", "machine_pressure_stop",
			"machine_temp_stop", "machine_sample_keep", "macmon_timeout"},
		Grants: []sdk.Grant{{Verb: "machine", To: []string{sdk.GrantSet(sdk.SetExpert), sdk.GrantSeat("lead", Name)}}},
		Seats:  []sdk.Seat{{Agent: "lead"}},
	}
}

// Host is what the module reads of the core.
type Host interface {
	sdk.CoreHost
	machine.Owners
}

// Deps is how the job runs macmon, ps and top; a nil Run runs them.
type Deps struct {
	Run func(ctx context.Context, env []string, name string, args ...string) ([]byte, error)
}

// Config is the limits over which a check's sample counts against it: the busiest CPU cluster's active share in percent,
// the swap used in GiB, the memory pressure in percent and the CPU temperature in °C.
type Config struct {
	CPUStop, SwapStop, PressureStop, TempStop int

	// SampleKeep is how long a sample stays; MacmonTimeout bounds macmon, which leaves ps its part of the job's timeout
	// when macmon hangs.
	SampleKeep, MacmonTimeout time.Duration
}

// Machine is the module over a host.
type Machine struct {
	h Host
	c Config
	d Deps
}

// New is the module over h.
func New(h Host, c Config, d Deps) *Machine {
	if d.Run == nil {
		d.Run = proc.OutputEnv
	}

	return &Machine{h: h, c: c, d: d}
}

// Declaration is the module with no run bound.
func Declaration() sdk.Module {
	return sdk.Module{Name: Name, Feature: Row(), Section: func() any { return DefaultSection() },
		Jobs: []sdk.Job{job(&sdk.JobSpec{ID: sdk.JobMachine, Rank: 300, Class: sdk.JobClassLocal,
			Every: 30 * time.Second, Timeout: 10 * time.Second,
			Label: "Machine",
			Does:  []string{"samples CPU, power and RAM", "names the heaviest processes", "drops samples past 7 days"}})},
		Sections: []sdk.BoardSection{{Key: KeyMachine, Routes: []string{routePatrol}, Keeper: true, View: (*MachineView)(nil)}},
		Reclaim: []sdk.Reclaim{{Class: classSamples, What: "machine samples and their processes past 7 days",
			Owns: sdk.Owned{Tables: []string{"machine_sample", "machine_proc"}}}},
	}
}

func job(spec *sdk.JobSpec) sdk.Job { return sdk.Job{JobSpec: *spec} }

// Module is Declaration with the job's run and the class set.
func (m *Machine) Module() sdk.Module {
	mod := Declaration()
	mod.Jobs[0].Run = m.sample

	mod.Sections[0].Build = func(ctx context.Context) (any, error) {
		return loadView(ctx, m.h.Store(Name).Read(), time.Now(), m.c.SwapStop)
	}

	rec := &mod.Reclaim[0]
	rec.Keep = m.c.SampleKeep
	rec.Held = func(ctx context.Context, now time.Time, keep time.Duration) (sdk.Held, error) {
		n, err := machine.NewRepository(m.h.Store(Name).Read()).Stale(ctx, now.Add(-keep))

		return sdk.Held{Count: int(n)}, err
	}
	rec.Drop = func(ctx context.Context, now time.Time, keep time.Duration) (string, error) {
		n, err := machine.NewRepository(m.h.Store(Name).Write()).Prune(ctx, now.Add(-keep))

		return sdk.SweepText(int(n), "machine sample rows"), err
	}

	return mod
}

// sample stores what macmon, ps and top read, what the others gave when one failed, and prunes past the keep. It
// prunes through the repository: a prune through the host would journal an event at almost every run.
func (m *Machine) sample(ctx context.Context) error {
	env := append(proc.Environ("LC_ALL"), "LC_ALL=C")
	host, herr := m.host(ctx, env)
	procs, perr := m.procs(ctx, env)

	if herr != nil && host == nil && procs == nil {
		return errors.Join(herr, perr)
	}

	repo := machine.NewRepository(m.h.Store(Name).Write())
	now := time.Now()
	serr := repo.Insert(ctx, &machine.Sample{At: now, Host: host, Procs: procs})
	_, derr := repo.Prune(ctx, now.Add(-m.c.SampleKeep))

	m.h.Push(KeyMachine)

	var cerr error
	if host != nil {
		cerr = m.judge(ctx, host, now)
	}

	return errors.Join(herr, perr, serr, derr, cerr)
}

// verdict is what one sample says of a check.
type verdict struct {
	check string
	ok    bool
	out   string
}

// judge feeds the checks what h says of them. A check with no result yet is fed a pass first: the registry takes a first
// result at once.
func (m *Machine) judge(ctx context.Context, h *machine.Host, now time.Time) error {
	reg := m.h.CheckRegistry()
	unknown := map[string]bool{}

	statuses := reg.Statuses()
	for i := range statuses {
		unknown[statuses[i].Name] = statuses[i].State == sdk.CheckUnknown
	}

	fed := false

	for _, v := range []verdict{m.cpu(h), m.memory(h), m.thermal(h)} {
		if unknown[v.check] {
			reg.Feed(v.check, true, v.out, now)
		}

		fed = reg.Feed(v.check, v.ok, v.out, now) || fed
	}

	if !fed {
		return nil
	}

	return m.h.ApplyChecks(ctx, now)
}

func (m *Machine) cpu(h *machine.Host) verdict {
	if len(h.Tiers) == 0 {
		return verdict{checkCPU, true, "no cluster in the sample"}
	}

	busiest := h.Tiers[0]
	for _, t := range h.Tiers[1:] {
		if t.ActiveRatio > busiest.ActiveRatio {
			busiest = t
		}
	}

	share := busiest.ActiveRatio * percent

	return verdict{checkCPU, share <= float64(m.c.CPUStop),
		fmt.Sprintf("%s cluster %.0f%% active, limit %d%%", busiest.Label, share, m.c.CPUStop)}
}

// memory is judged by the swap alone when the sample has no pressure.
func (m *Machine) memory(h *machine.Host) verdict {
	swap := float64(h.SwapUsed) / gib
	ok := swap <= float64(m.c.SwapStop)
	pressure := "pressure unread"

	if p := h.MemPressure; p != nil {
		ok = ok && *p <= m.c.PressureStop
		pressure = fmt.Sprintf("pressure %d%%, limit %d%%", *p, m.c.PressureStop)
	}

	return verdict{checkMemory, ok, fmt.Sprintf("swap %.1f GiB, limit %d GiB; %s", swap, m.c.SwapStop, pressure)}
}

func (m *Machine) thermal(h *machine.Host) verdict {
	return verdict{checkThermal, h.CPUTemp <= float64(m.c.TempStop),
		fmt.Sprintf("CPU %.0f°C, limit %d°C", h.CPUTemp, m.c.TempStop)}
}

func (m *Machine) host(ctx context.Context, env []string) (*machine.Host, error) {
	ctx, cancel := context.WithTimeout(ctx, m.c.MacmonTimeout)
	defer cancel()

	out, err := m.d.Run(ctx, env, "macmon", machine.MacmonArgs()...)
	if err != nil {
		return nil, fmt.Errorf("sample the host: %w", err)
	}

	h, err := machine.ParseHost(out)
	if err != nil {
		return nil, err
	}

	return &h, nil
}

// procs are the heaviest processes with their owners and footprints; they come unowned when the owners cannot be read,
// without footprints when top fails.
func (m *Machine) procs(ctx context.Context, env []string) ([]machine.Proc, error) {
	owners, oerr := m.h.MachineOwners(ctx)

	out, err := m.d.Run(ctx, env, "ps", machine.PSArgs()...)
	if err != nil {
		return nil, errors.Join(oerr, fmt.Errorf("sample the processes: %w", err))
	}

	list, err := machine.ParsePS(out)
	if err != nil {
		return nil, errors.Join(oerr, err)
	}

	byPID, terr := m.footprints(ctx, env)
	list = machine.WithFootprints(machine.Attribute(list, owners), byPID)

	return machine.Heavy(list), errors.Join(oerr, terr)
}

// footprints are the memory footprints by pid.
func (m *Machine) footprints(ctx context.Context, env []string) (map[int]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, topTimeout)
	defer cancel()

	out, err := m.d.Run(ctx, env, toolTop, machine.TopArgs()...)
	if err != nil {
		return nil, fmt.Errorf("sample the footprints: %w", err)
	}

	return machine.ParseTop(out)
}
