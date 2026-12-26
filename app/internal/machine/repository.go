package machine

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"patrol/internal/store"
)

const sampleColumns = `at, tiers, cpu_usage, all_power, cpu_power, gpu_power, ane_power, ram_power, sys_power,
	cpu_temp, gpu_temp, ram_used, ram_total, swap_used, swap_total, mem_pressure, fans, cpu_temp_max, low_power`

// Repository keeps the samples; a sample's key is its time in Unix milliseconds.
type Repository struct{ db *sql.DB }

func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

// Insert writes a sample and its processes together.
func (r *Repository) Insert(ctx context.Context, s *Sample) error {
	at := s.At.UnixMilli()

	return store.Tx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		args, err := hostArgs(s.Host)
		if err != nil {
			return err
		}

		_, err = store.Exec(ctx, tx, `INSERT INTO machine_sample (`+sampleColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, append(append([]any{at}, args...), s.LowPower)...)
		if err != nil {
			return fmt.Errorf("insert machine sample: %w", err)
		}

		for i := range s.Procs {
			p := &s.Procs[i]

			_, err = store.Exec(ctx, tx, `INSERT INTO machine_proc
				(at, pid, ppid, cpu, rss, footprint, elapsed, pri, command, owner, item, step, session)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				at, p.PID, p.PPID, p.CPU, p.RSS, p.Footprint, p.Elapsed, p.PRI, p.Command,
				p.Owner.Name, p.Owner.Item, p.Owner.Step, p.Owner.Session)
			if err != nil {
				return fmt.Errorf("insert machine process: %w", err)
			}
		}

		return nil
	})
}

// hostArgs are the host columns of sampleColumns, all NULL without a host.
func hostArgs(h *Host) ([]any, error) {
	const columns = 17

	if h == nil {
		return make([]any, columns), nil
	}

	tiers, err := json.Marshal(h.Tiers)
	if err != nil {
		return nil, fmt.Errorf("cpu tiers: %w", err)
	}

	var fans sql.NullString

	if len(h.Fans) > 0 {
		b, ferr := json.Marshal(h.Fans)
		if ferr != nil {
			return nil, fmt.Errorf("fans: %w", ferr)
		}

		fans = sql.NullString{String: string(b), Valid: true}
	}

	return []any{string(tiers), h.CPUUsage, h.AllPower, h.CPUPower, h.GPUPower, h.ANEPower, h.RAMPower, h.SysPower,
		h.CPUTemp, h.GPUTemp, h.RAMUsed, h.RAMTotal, h.SwapUsed, h.SwapTotal, h.MemPressure, fans,
		sql.NullFloat64{Float64: h.CPUMax, Valid: h.CPUMax != 0}}, nil
}

func scanSample(s store.Scanner) (Sample, error) {
	var (
		at    int64
		tiers sql.NullString
		f     [10]sql.NullFloat64
		n     [4]sql.NullInt64

		pressure *int
		fans     sql.NullString
		lowPower *bool
	)

	err := s.Scan(&at, &tiers, &f[0], &f[1], &f[2], &f[3], &f[4], &f[5], &f[6], &f[7], &f[8], &n[0], &n[1], &n[2], &n[3],
		&pressure, &fans, &f[9], &lowPower)
	if err != nil {
		return Sample{}, err
	}

	out := Sample{At: time.UnixMilli(at), LowPower: lowPower}
	if !tiers.Valid {
		return out, nil
	}

	out.Host = &Host{CPUUsage: f[0].Float64, AllPower: f[1].Float64, CPUPower: f[2].Float64, GPUPower: f[3].Float64,
		ANEPower: f[4].Float64, RAMPower: f[5].Float64, SysPower: f[6].Float64, CPUTemp: f[7].Float64,
		GPUTemp: f[8].Float64, RAMUsed: n[0].Int64, RAMTotal: n[1].Int64, SwapUsed: n[2].Int64, SwapTotal: n[3].Int64,
		MemPressure: pressure, CPUMax: f[9].Float64}

	if uerr := json.Unmarshal([]byte(tiers.String), &out.Host.Tiers); uerr != nil {
		return Sample{}, fmt.Errorf("cpu tiers: %w", uerr)
	}

	if fans.Valid {
		if uerr := json.Unmarshal([]byte(fans.String), &out.Host.Fans); uerr != nil {
			return Sample{}, fmt.Errorf("fans: %w", uerr)
		}
	}

	return out, nil
}

func scanProc(s store.Scanner) (Proc, error) {
	var p Proc

	err := s.Scan(&p.PID, &p.PPID, &p.CPU, &p.RSS, &p.Footprint, &p.Elapsed, &p.PRI, &p.Command,
		&p.Owner.Name, &p.Owner.Item, &p.Owner.Step, &p.Owner.Session)

	return p, err
}

// Recent are the last n samples without their processes, oldest first.
func (r *Repository) Recent(ctx context.Context, n int) ([]Sample, error) {
	list, err := store.All(ctx, r.db, scanSample, `SELECT `+sampleColumns+` FROM machine_sample ORDER BY at DESC LIMIT ?`, n)
	if err != nil {
		return nil, fmt.Errorf("read machine samples: %w", err)
	}

	slices.Reverse(list)

	return list, nil
}

// Since are the samples from the time on without their processes, oldest first; a sample with no host stays.
func (r *Repository) Since(ctx context.Context, from time.Time) ([]Sample, error) {
	list, err := store.All(ctx, r.db, scanSample, `SELECT `+sampleColumns+` FROM machine_sample WHERE at >= ? ORDER BY at`,
		from.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("read machine samples: %w", err)
	}

	return list, nil
}

// Procs are the samples at the given times with their processes, most CPU first; a time with no sample is left out.
func (r *Repository) Procs(ctx context.Context, at []time.Time) ([]Sample, error) {
	out := make([]Sample, 0, len(at))

	for _, t := range at {
		procs, err := store.All(ctx, r.db, scanProc, `SELECT pid, ppid, cpu, rss, footprint, elapsed, pri, command,
			owner, item, step, session FROM machine_proc WHERE at = ? ORDER BY cpu DESC, rss DESC, pid`, t.UnixMilli())
		if err != nil {
			return nil, fmt.Errorf("read machine processes: %w", err)
		}

		if len(procs) > 0 {
			out = append(out, Sample{At: t, Procs: procs})
		}
	}

	return out, nil
}

// Latest is the newest sample with its processes, most CPU first; nil when there is none.
func (r *Repository) Latest(ctx context.Context) (*Sample, error) {
	s, err := scanSample(r.db.QueryRowContext(ctx, `SELECT `+sampleColumns+` FROM machine_sample ORDER BY at DESC LIMIT 1`))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil //nolint:nilnil // no sample is no error
	}

	if err != nil {
		return nil, fmt.Errorf("read the latest machine sample: %w", err)
	}

	s.Procs, err = store.All(ctx, r.db, scanProc, `SELECT pid, ppid, cpu, rss, footprint, elapsed, pri, command,
		owner, item, step, session FROM machine_proc
		WHERE at = ? ORDER BY cpu DESC, rss DESC, pid`, s.At.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("read machine processes: %w", err)
	}

	return &s, nil
}

// Stale counts the rows Prune deletes.
func (r *Repository) Stale(ctx context.Context, before time.Time) (int64, error) {
	var n int64

	err := r.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM machine_sample WHERE at < ?1) +
		(SELECT count(*) FROM machine_proc WHERE at < ?1)`, before.UnixMilli()).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count machine samples: %w", err)
	}

	return n, nil
}

// Prune deletes the samples before the cutoff with their processes and returns how many rows went.
func (r *Repository) Prune(ctx context.Context, before time.Time) (int64, error) {
	var total int64

	err := store.Tx(ctx, r.db, func(ctx context.Context, tx *sql.Tx) error {
		total = 0

		for _, q := range []string{`DELETE FROM machine_proc WHERE at < ?`, `DELETE FROM machine_sample WHERE at < ?`} {
			res, err := store.Exec(ctx, tx, q, before.UnixMilli())
			if err != nil {
				return fmt.Errorf("prune machine samples: %w", err)
			}

			n, err := res.RowsAffected()
			if err != nil {
				return fmt.Errorf("prune machine samples: %w", err)
			}

			total += n
		}

		return nil
	})

	return total, err
}
