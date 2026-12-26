// Package machine is what loads the Mac: the host reading of macmon and the processes of ps and top with their owners.
package machine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"patrol/internal/secret"
)

const (
	// SelfOwner names patrol's own process and what it starts that no nearer owner claims.
	SelfOwner = "patrol"

	heavyTop     = 5
	commandRunes = 200
	psNumbers    = 6
	kib          = 1024
	// unitBits is the shift between two of top's size units.
	unitBits = 10
	// perMinute is the base of etime's clock.
	perMinute     = 60
	secondsPerDay = 24 * perMinute * perMinute

	// nearBelow is how far under the temperature limit the Mac counts as near it, in °C.
	nearBelow = 10

	// StaleAfter is the age from which a sample is no current reading.
	StaleAfter = 3 * time.Minute

	// A Mac under smallMemory, or with smallCores and fewer, is small.
	smallMemory = 24 << 30
	smallCores  = 10

	percent  = 100
	gibBytes = 1 << 30

	toolSysctl = "/usr/sbin/sysctl"
)

// Size is what the Mac has: CPU cores and RAM in bytes.
type Size struct {
	Cores  int
	Memory int64
}

// Small says the defaults are too heavy for a Mac of this size.
func (s Size) Small() bool { return s.Memory < smallMemory || s.Cores <= smallCores }

// ReadSize reads the Mac's size by sysctl through run.
func ReadSize(ctx context.Context, run func(ctx context.Context, name string, args ...string) ([]byte, error)) (Size, error) {
	out, err := run(ctx, toolSysctl, "-n", "hw.ncpu", "hw.memsize")
	if err != nil {
		return Size{}, fmt.Errorf("sysctl: %w", err)
	}

	f := strings.Fields(string(out))
	if len(f) != 2 { //nolint:mnd // cores and bytes
		return Size{}, fmt.Errorf("sysctl: %w %q", errReply, cut(string(out)))
	}

	cores, e1 := strconv.Atoi(f[0])
	memory, e2 := strconv.ParseInt(f[1], 10, 64)

	if err = errors.Join(e1, e2); err != nil || cores <= 0 || memory <= 0 {
		return Size{}, fmt.Errorf("sysctl: %w %q", errReply, cut(string(out)))
	}

	return Size{Cores: cores, Memory: memory}, nil
}

// PSArgs are the arguments of the ps ParsePS reads.
func PSArgs() []string { return psArgs("pid=,ppid=,pcpu=,rss=,etime=,pri=,command=") }

// psArgs list every process; without -ww ps cuts the last column.
func psArgs(columns string) []string { return []string{"-axww", "-o", columns} }

// TopArgs are the arguments of the top ParseTop reads.
func TopArgs() []string { return []string{"-l", "1", "-stats", "pid,mem"} }

// FSEventsDArgs are the arguments of the ps ParseFSEventsD reads.
func FSEventsDArgs() []string { return psArgs("pid=,time=,rss=,comm=") }

// MacmonArgs are the arguments of the macmon run ParseHost reads.
func MacmonArgs() []string { return []string{"pipe", "-s", "1", "--soc-info"} }

type (
	// Tier is one CPU cluster; the ratios are 0..1.
	Tier struct {
		Label       string  `json:"label"`
		Cores       int     `json:"cores"`
		FreqMHz     int     `json:"freq_mhz"`
		ActiveRatio float64 `json:"active_ratio"`
		ScaledRatio float64 `json:"scaled_ratio"`
	}

	// Fan is one fan's speed.
	Fan struct {
		Name   string  `json:"name"`
		RPM    float64 `json:"rpm"`
		MaxRPM float64 `json:"max_rpm"`
	}

	// Host is the machine at one moment: power in watts, temperatures in °C, memory in bytes.
	Host struct {
		Tiers []Tier
		// CPUUsage is 0..1.
		CPUUsage                                                   float64
		AllPower, CPUPower, GPUPower, ANEPower, RAMPower, SysPower float64
		// CPUTemp and GPUTemp are averages over the sensors, CPUMax the hottest CPU sensor, 0 when unread.
		CPUTemp, GPUTemp, CPUMax               float64
		RAMUsed, RAMTotal, SwapUsed, SwapTotal int64
		// MemPressure is the memory pressure in percent; nil when the reply has none.
		MemPressure *int
		// Fans is nil on a Mac without fans.
		Fans []Fan
	}

	// Owner is who started a process; the zero Owner is none of patrol's.
	Owner struct {
		Name    string
		Item    int64
		Step    string
		Session string
	}

	// Proc is one process: CPU in percent of a core, RSS and Footprint (top's mem, nil when unread) in bytes, Elapsed in
	// seconds, PRI as ps prints it, 0 if not recorded.
	Proc struct {
		PID, PPID    int
		CPU          float64
		RSS, Elapsed int64
		Footprint    *int64
		PRI          int
		Command      string
		Owner        Owner
	}

	// Usage is what one process has used: CPUTime since it started, RSS in bytes.
	Usage struct {
		PID     int
		CPUTime time.Duration
		RSS     int64
	}

	// Sample is one reading; Host is nil when macmon gave none.
	Sample struct {
		At    time.Time
		Host  *Host
		Procs []Proc
		// LowPower is macOS's Low Power Mode, nil when unread.
		LowPower *bool
	}
)

var errReply = errors.New("unexpected reply")

// Hottest is the hottest CPU sensor in °C, the average when that is unread.
func (h *Host) Hottest() float64 { return max(h.CPUMax, h.CPUTemp) }

// NearStop says the hottest CPU sensor is over the limit stop or close under it.
func (h *Host) NearStop(stop int) bool { return h.Hottest() >= float64(stop-nearBelow) }

// CPUShare is the active share of all cores in percent; not ok without a cluster.
func (h *Host) CPUShare() (share float64, ok bool) {
	var (
		active float64
		cores  int
	)

	for _, t := range h.Tiers {
		active += t.ActiveRatio * float64(t.Cores)
		cores += t.Cores
	}

	if cores == 0 {
		return 0, false
	}

	return active / float64(cores) * percent, true
}

// MemoryOver says the swap in GiB or the pressure in percent is over its limit.
func (h *Host) MemoryOver(swapStop, pressureStop int) bool {
	return float64(h.SwapUsed)/gibBytes > float64(swapStop) || h.MemPressure != nil && *h.MemPressure > pressureStop
}

// TempOver says the hottest CPU sensor is over the limit stop.
func (h *Host) TempOver(stop int) bool { return h.Hottest() > float64(stop) }

// LastHost is the newest sample of list, oldest first, that has a host; nil without one.
func LastHost(list []Sample) *Sample {
	for i := range slices.Backward(list) {
		if list[i].Host != nil {
			return &list[i]
		}
	}

	return nil
}

// ParseHost reads one line of `macmon pipe --soc-info`; the ecpu_ and pcpu_ fields repeat the tiers under other names.
func ParseHost(out []byte) (Host, error) {
	var r struct {
		CPUTiers []struct {
			Label       string     `json:"label"`
			Cores       []struct{} `json:"cores"`
			FreqMHz     int        `json:"freq_mhz"`
			ActiveRatio float64    `json:"active_ratio"`
			ScaledRatio float64    `json:"scaled_ratio"`
		} `json:"cpu_tiers"`
		CPUUsage float64 `json:"cpu_usage_pct"`
		AllPower float64 `json:"all_power"`
		CPUPower float64 `json:"cpu_power"`
		GPUPower float64 `json:"gpu_power"`
		ANEPower float64 `json:"ane_power"`
		RAMPower float64 `json:"ram_power"`
		SysPower float64 `json:"sys_power"`
		Temp     *struct {
			CPU float64 `json:"cpu_temp_avg"`
			GPU float64 `json:"gpu_temp_avg"`
		} `json:"temp"`
		Memory *struct {
			RAMTotal  int64 `json:"ram_total"`
			RAMUsage  int64 `json:"ram_usage"`
			SwapTotal int64 `json:"swap_total"`
			SwapUsage int64 `json:"swap_usage"`
			Pressure  *int  `json:"pressure_percent"`
		} `json:"memory"`
		Fans []Fan `json:"fans"`
	}

	if err := json.Unmarshal(out, &r); err != nil {
		return Host{}, fmt.Errorf("macmon: %w", err)
	}

	if len(r.CPUTiers) == 0 || r.Memory == nil || r.Temp == nil {
		return Host{}, fmt.Errorf("macmon: %w: no cpu_tiers, memory or temp", errReply)
	}

	h := Host{
		CPUUsage: r.CPUUsage, AllPower: r.AllPower, CPUPower: r.CPUPower, GPUPower: r.GPUPower, ANEPower: r.ANEPower,
		RAMPower: r.RAMPower, SysPower: r.SysPower, CPUTemp: r.Temp.CPU, GPUTemp: r.Temp.GPU,
		RAMUsed: r.Memory.RAMUsage, RAMTotal: r.Memory.RAMTotal,
		SwapUsed: r.Memory.SwapUsage, SwapTotal: r.Memory.SwapTotal, MemPressure: r.Memory.Pressure,
	}

	if len(r.Fans) > 0 {
		h.Fans = r.Fans
	}

	for _, t := range r.CPUTiers {
		h.Tiers = append(h.Tiers, Tier{Label: t.Label, Cores: len(t.Cores), FreqMHz: t.FreqMHz,
			ActiveRatio: t.ActiveRatio, ScaledRatio: t.ScaledRatio})
	}

	return h, nil
}

// ParsePS reads the lines of ps run with PSArgs in the C locale.
func ParsePS(out []byte) ([]Proc, error) {
	var procs []Proc

	for line := range strings.Lines(string(out)) {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}

		p, err := parseProc(line)
		if err != nil {
			return nil, fmt.Errorf("ps line %q: %w", cut(line), err)
		}

		procs = append(procs, p)
	}

	return procs, nil
}

func parseProc(line string) (Proc, error) {
	var f [psNumbers]string

	rest := line

	for i := range f {
		at := strings.IndexByte(rest, ' ')
		if at < 0 {
			return Proc{}, errReply
		}

		f[i], rest = rest[:at], strings.TrimLeft(rest[at:], " ")
	}

	pid, e1 := strconv.Atoi(f[0])
	ppid, e2 := strconv.Atoi(f[1])
	cpu, e3 := strconv.ParseFloat(f[2], 64)
	rss, e4 := strconv.ParseInt(f[3], 10, 64)
	elapsed, e5 := parseElapsed(f[4])

	pri, e6 := strconv.Atoi(f[5])

	if err := errors.Join(e1, e2, e3, e4, e5, e6); err != nil {
		return Proc{}, err
	}

	return Proc{PID: pid, PPID: ppid, CPU: cpu, RSS: rss * kib, Elapsed: elapsed, PRI: pri, Command: rest}, nil
}

// parseElapsed reads ps's etime, [[dd-]hh:]mm:ss, as seconds.
func parseElapsed(s string) (int64, error) {
	days, clock, found := strings.Cut(s, "-")
	if !found {
		days, clock = "0", s
	}

	parts := strings.Split(clock, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, fmt.Errorf("etime %q: %w", s, errReply)
	}

	d, err := strconv.ParseInt(days, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("etime %q: %w", s, err)
	}

	var secs int64

	for _, p := range parts {
		n, perr := strconv.ParseInt(p, 10, 64)
		if perr != nil {
			return 0, fmt.Errorf("etime %q: %w", s, perr)
		}

		secs = secs*perMinute + n
	}

	return d*secondsPerDay + secs, nil
}

// ParseFSEventsD reads the fseventsd row of ps run with FSEventsDArgs in the C locale.
func ParseFSEventsD(out []byte) (Usage, error) {
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) < 4 || filepath.Base(strings.Join(f[3:], " ")) != "fseventsd" {
			continue
		}

		pid, e1 := strconv.Atoi(f[0])
		cpu, e2 := parseCPUTime(f[1])
		rss, e3 := strconv.ParseInt(f[2], 10, 64)

		if err := errors.Join(e1, e2, e3); err != nil {
			return Usage{}, fmt.Errorf("ps line %q: %w", cut(line), err)
		}

		return Usage{PID: pid, CPUTime: cpu, RSS: rss * kib}, nil
	}

	return Usage{}, fmt.Errorf("ps: %w: no fseventsd process", errReply)
}

// parseCPUTime reads ps's time, [[dd-]hh:]mm:ss[.ff]; without hours the minutes pass 59.
func parseCPUTime(s string) (time.Duration, error) {
	whole, frac, _ := strings.Cut(s, ".")

	secs, err := parseElapsed(whole)
	if err != nil {
		return 0, err
	}

	var part time.Duration

	if frac != "" {
		if part, err = time.ParseDuration("0." + frac + "s"); err != nil {
			return 0, fmt.Errorf("time %q: %w", s, err)
		}
	}

	return time.Duration(secs)*time.Second + part, nil
}

// ParseTop reads the memory footprint in bytes by pid from top run with TopArgs; a pid with no positive size is left out.
func ParseTop(out []byte) (map[int]int64, error) {
	var byPID map[int]int64

	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)

		switch {
		case len(f) < 2: //nolint:mnd // a row starts with pid and mem
		case byPID == nil:
			if f[0] == "PID" && f[1] == "MEM" {
				byPID = map[int]int64{}
			}
		default:
			pid, err := strconv.Atoi(f[0])
			if size, ok := parseSize(f[1]); ok && err == nil {
				byPID[pid] = size
			}
		}
	}

	if byPID == nil {
		return nil, fmt.Errorf("top: %w: no PID MEM header", errReply)
	}

	return byPID, nil
}

// parseSize reads top's size, a count with a binary unit.
func parseSize(s string) (int64, bool) {
	if s == "" {
		return 0, false
	}

	i := strings.IndexByte("BKMGT", s[len(s)-1])
	if i < 0 {
		return 0, false
	}

	unit := int64(1) << (unitBits * i)
	n, err := strconv.ParseInt(s[:len(s)-1], 10, 64)

	return n * unit, err == nil && n > 0 && n <= math.MaxInt64/unit
}

// WithFootprints gives each process the footprint of its pid in byPID.
func WithFootprints(procs []Proc, byPID map[int]int64) []Proc {
	out := slices.Clone(procs)

	for i := range out {
		if size, ok := byPID[out[i].PID]; ok {
			out[i].Footprint = &size
		}
	}

	return out
}

// Attribute gives each process the owner of its nearest ancestor in owners, itself included.
func Attribute(procs []Proc, owners map[int]Owner) []Proc {
	parents := make(map[int]int, len(procs))
	for i := range procs {
		parents[procs[i].PID] = procs[i].PPID
	}

	out := slices.Clone(procs)

	for i := range out {
		seen := map[int]bool{}

		for pid := out[i].PID; pid > 0 && !seen[pid]; pid = parents[pid] {
			if o, ok := owners[pid]; ok {
				out[i].Owner = o

				break
			}

			seen[pid] = true
		}
	}

	return out
}

// Heavy is the top processes by CPU, by RSS and by footprint plus each item owner's tree root, most CPU first, the
// sampling ps left out; each command is cut, or redacted when it holds a secret.
func Heavy(procs []Proc) []Proc {
	sampler := strings.Join(append([]string{"ps"}, PSArgs()...), " ")
	list := slices.DeleteFunc(slices.Clone(procs), func(p Proc) bool {
		return p.Owner.Name == SelfOwner && p.Command == sampler
	})

	keep := itemRoots(list)

	// The footprint sort goes first, so the result stays most CPU first.
	slices.SortStableFunc(list, func(a, b Proc) int { return cmp.Compare(footprint(b.Footprint), footprint(a.Footprint)) })

	for i := range min(heavyTop, len(list)) {
		if list[i].Footprint != nil {
			keep[list[i].PID] = true
		}
	}

	for _, by := range []func(a, b Proc) int{
		func(a, b Proc) int { return cmp.Compare(b.RSS, a.RSS) },
		func(a, b Proc) int { return cmp.Compare(b.CPU, a.CPU) },
	} {
		slices.SortStableFunc(list, by)

		for i := range min(heavyTop, len(list)) {
			keep[list[i].PID] = true
		}
	}

	list = slices.DeleteFunc(list, func(p Proc) bool { return !keep[p.PID] })

	for i := range list {
		list[i].Command = cut(secret.Mask(list[i].Command))
	}

	return list
}

// footprint is a footprint for ordering, 0 when unread.
func footprint(f *int64) int64 {
	if f == nil {
		return 0
	}

	return *f
}

// itemRoots are the pids of an item's processes whose parent is not in procs or has another owner.
func itemRoots(procs []Proc) map[int]bool {
	owners := make(map[int]Owner, len(procs))
	for i := range procs {
		owners[procs[i].PID] = procs[i].Owner
	}

	roots := map[int]bool{}

	for i := range procs {
		p := &procs[i]
		if parent, ok := owners[p.PPID]; p.Owner.Item != 0 && (!ok || parent != p.Owner) {
			roots[p.PID] = true
		}
	}

	return roots
}

// cut keeps the start of a command: its argv may hold a whole prompt or a secret.
func cut(s string) string {
	if r := []rune(s); len(r) > commandRunes {
		return string(r[:commandRunes])
	}

	return s
}
