package machine

import (
	"cmp"
	"context"
	"slices"
	"time"

	"patrol/sdk"
	"patrol/sdk/machine"
)

// KeyMachine is the board key of the load section.
const KeyMachine = "machine"

const (
	loadWindow   = time.Hour
	loadBucket   = time.Minute
	loadTopWorst = 10
)

// loadView reads the last hour from db; a process footprint over swapStop GiB marks its row.
func loadView(ctx context.Context, db sdk.Conn, now time.Time, swapStop int) (*MachineView, error) {
	repo := machine.NewRepository(db)

	samples, err := repo.Since(ctx, now.Add(-loadWindow))
	if err != nil {
		return nil, err
	}

	v := &MachineView{Samples: make([]LoadPoint, 0, len(samples)), Now: []LoadProc{}}
	for i := range samples {
		v.Samples = append(v.Samples, point(&samples[i]))
	}

	if len(samples) == 0 {
		return v, nil
	}

	if latest, lerr := repo.Latest(ctx); lerr != nil {
		return nil, lerr
	} else if latest != nil {
		v.Now = overFirst(procsOf(latest.Procs, swapStop))
	}

	v.Worst, err = worstMinute(ctx, repo, samples, swapStop)

	return v, err
}

func point(s *machine.Sample) LoadPoint {
	p := LoadPoint{At: s.At.Unix()}
	h := s.Host

	if h == nil {
		return p
	}

	p.Host = true
	p.RAMUsed, p.RAMTotal, p.SwapUsed, p.SwapTotal = h.RAMUsed, h.RAMTotal, h.SwapUsed, h.SwapTotal
	p.CPUTemp, p.GPUTemp, p.SysPower, p.CPUPower, p.GPUPower = h.CPUTemp, h.GPUTemp, h.SysPower, h.CPUPower, h.GPUPower

	for _, t := range h.Tiers {
		p.Tiers = append(p.Tiers, LoadTier{Label: t.Label, Active: t.ActiveRatio})
	}

	return p
}

func procsOf(list []machine.Proc, swapStop int) []LoadProc {
	out := make([]LoadProc, 0, len(list))
	for i := range list {
		p := &list[i]
		out = append(out, LoadProc{PID: p.PID, CPU: p.CPU, RSS: p.RSS, Command: p.Command,
			Footprint: p.Footprint, Over: p.Footprint != nil && *p.Footprint > int64(swapStop)*gib,
			Owner: p.Owner.Name, Item: p.Owner.Item, Step: p.Owner.Step, Session: p.Owner.Session})
	}

	return out
}

// overFirst moves the rows over the limit first, each group keeping its order.
func overFirst(procs []LoadProc) []LoadProc {
	rank := func(p LoadProc) int {
		if p.Over {
			return 0
		}

		return 1
	}

	slices.SortStableFunc(procs, func(a, b LoadProc) int { return cmp.Compare(rank(a), rank(b)) })

	return procs
}

// higher is the larger of two footprints, nil only when both are unread.
func higher(a, b *int64) *int64 {
	if a == nil || (b != nil && *b > *a) {
		return b
	}

	return a
}

// minuteBucket is the samples of one clock minute that have a host.
type minuteBucket struct {
	sum float64
	n   int
	at  []time.Time
}

// busiestMinute is the clock minute, as unix seconds, with the highest mean cpu_usage and its samples, ties going to
// the later one; ok is false when no sample has a host.
func busiestMinute(samples []machine.Sample) (minute int64, mean float64, b *minuteBucket, ok bool) {
	byMinute := map[int64]*minuteBucket{}

	for i := range samples {
		s := &samples[i]
		if s.Host == nil {
			continue
		}

		k := s.At.Truncate(loadBucket).Unix()

		if byMinute[k] == nil {
			byMinute[k] = &minuteBucket{}
		}

		byMinute[k].sum += s.Host.CPUUsage
		byMinute[k].n++
		byMinute[k].at = append(byMinute[k].at, s.At)
	}

	mean = -1

	for k, bk := range byMinute {
		if m := bk.sum / float64(bk.n); m > mean || (m == mean && k > minute) {
			minute, mean, b = k, m, bk
		}
	}

	return minute, mean, b, b != nil
}

// mergedProcs is the processes of the samples, one per pid and command with the highest CPU, RSS and footprint, most
// CPU first.
func mergedProcs(withProcs []machine.Sample, swapStop int) []LoadProc {
	type key struct {
		pid     int
		command string
	}

	merged := map[key]*LoadProc{}

	for i := range withProcs {
		for _, p := range procsOf(withProcs[i].Procs, swapStop) {
			k := key{p.PID, p.Command}
			if m := merged[k]; m != nil {
				m.CPU, m.RSS = max(m.CPU, p.CPU), max(m.RSS, p.RSS)
				m.Footprint, m.Over = higher(m.Footprint, p.Footprint), m.Over || p.Over

				continue
			}

			merged[k] = &p
		}
	}

	procs := make([]LoadProc, 0, len(merged))
	for _, p := range merged {
		procs = append(procs, *p)
	}

	slices.SortFunc(procs, func(a, b LoadProc) int {
		return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(b.RSS, a.RSS), cmp.Compare(a.PID, b.PID))
	})

	return procs
}

// worstMinute is the clock minute with the highest mean cpu_usage over the samples that have a host; its processes are
// the union over its samples. Nil when no sample has a host.
func worstMinute(ctx context.Context, repo *machine.Repository, samples []machine.Sample,
	swapStop int,
) (*WorstMinute, error) {
	minute, mean, b, ok := busiestMinute(samples)
	if !ok {
		return nil, nil //nolint:nilnil // no sample with a host: no worst minute
	}

	withProcs, err := repo.Procs(ctx, b.at)
	if err != nil {
		return nil, err
	}

	procs := overFirst(mergedProcs(withProcs, swapStop))

	return &WorstMinute{At: minute, CPU: mean * percent, Procs: procs[:min(len(procs), loadTopWorst)]}, nil
}
