package standby

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ErrReply is a reply of docker or kubectl the parsers cannot read.
var ErrReply = errors.New("unreadable reply")

// MakeLabelKey is the label key `patrol make` puts on its containers.
const MakeLabelKey = "dev.patrol.make"

// MakeRunLabelKey is the label key naming the `patrol make` run of a container.
const MakeRunLabelKey = "patrol.make.run"

// Owner tells patrol's own containers from the rest: Label is the key `patrol make` puts on its containers, Cluster
// the managed kind cluster, empty while kind is unmanaged.
type Owner struct{ Cluster, Label string }

type (
	// Container is a row of `docker ps -a`. Mine is a container patrol started: a labelled one, or a node of the managed
	// kind cluster (Kind). Cluster names the kind cluster a node belongs to, whoever's.
	Container struct {
		ID, Name, Image, State, Cluster string
		Run                             string // the `patrol make` run labelled on it
		Created                         int64
		Running, Mine, Kind             bool
	}

	// Use is what `docker stats` reports: CPU in percent of one core, memory in bytes, in total and for the running nodes
	// of the managed cluster.
	Use struct {
		CPU       float64
		Mem       int64
		MemLimit  int64
		KindCPU   float64
		KindMem   int64
		KindNodes int
	}

	// DiskRow is a row of `docker system df`; Percent is nil where docker prints none.
	DiskRow struct {
		Type          string
		Size          int64
		Reclaimable   int64
		Percent       *int
		Active, Total int
	}

	// Namespace is a kind namespace with its pods and those not ready.
	Namespace struct {
		Name           string
		Pods, NotReady int
	}
)

const (
	kibi          = 1 << 10
	kilo          = 1e3
	noValue       = "--"
	stateRunning  = "running"
	createdLayout = "2006-01-02 15:04:05 -0700 MST"
	sizeSplit     = " / "
	podSucceeded  = "Succeeded"
	podRunning    = "Running"
	condReady     = "Ready"
	condTrue      = "True"
)

// lines runs fn over each non-blank line of data; a line fn refuses is an error naming it.
func lines(data []byte, fn func(line []byte) error) error {
	for n, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}

		if err := fn([]byte(line)); err != nil {
			return fmt.Errorf("%w: line %d: %w", ErrReply, n+1, err)
		}
	}

	return nil
}

var errNoField = errors.New("field missing")

func decode(data []byte, v any) error {
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("json: %w", err)
	}

	return nil
}

// ParseContainers reads the lines of `docker ps -a --format json`.
func ParseContainers(data []byte, o Owner) ([]Container, error) {
	var list []Container

	err := lines(data, func(line []byte) error {
		var r struct {
			ID, Names, Image, State, Labels, CreatedAt string
		}

		if err := decode(line, &r); err != nil {
			return err
		}

		if r.ID == "" {
			return fmt.Errorf("%w: ID", errNoField)
		}

		labels := parseLabels(r.Labels)
		c := Container{ID: r.ID, Name: strings.Split(r.Names, ",")[0], Image: r.Image, State: r.State, Running: r.State == stateRunning}
		c.Cluster, c.Run = labels[kindClusterLabel], labels[MakeRunLabelKey]
		c.Kind = c.Cluster != "" && c.Cluster == o.Cluster
		_, labelled := labels[o.Label]
		c.Mine = c.Kind || o.Label != "" && labelled

		if t, terr := time.Parse(createdLayout, r.CreatedAt); terr == nil {
			c.Created = t.Unix()
		}

		list = append(list, c)

		return nil
	})
	if err != nil {
		return nil, err
	}

	return list, nil
}

// parseLabels splits docker's `k=v,k=v`; a part with no `=` goes on the value before it.
func parseLabels(s string) map[string]string {
	out := map[string]string{}
	last := ""

	for part := range strings.SplitSeq(s, ",") {
		if k, v, ok := strings.Cut(part, "="); ok {
			out[k], last = v, k

			continue
		}

		if last != "" {
			out[last] += "," + part
		}
	}

	return out
}

// ParseStats reads the lines of `docker stats --no-stream --format json` and sums them, each row joined to list by its
// full container ID; a row with no container there counts in the total only.
func ParseStats(data []byte, list []Container) (Use, error) {
	var use Use

	for i := range list {
		if list[i].Kind && list[i].Running {
			use.KindNodes++
		}
	}

	err := lines(data, func(line []byte) error {
		var r struct{ Container, CPUPerc, MemUsage string }

		if err := decode(line, &r); err != nil {
			return err
		}

		if r.Container == "" {
			return fmt.Errorf("%w: Container", errNoField)
		}

		cpu, mem, limit, err := statsRow(r.CPUPerc, r.MemUsage)
		if err != nil {
			return err
		}

		use.CPU += cpu
		use.Mem += mem
		use.MemLimit = max(use.MemLimit, limit)

		if i := slices.IndexFunc(list, func(c Container) bool { return c.ID == r.Container }); i >= 0 && list[i].Kind {
			use.KindCPU += cpu
			use.KindMem += mem
		}

		return nil
	})
	if err != nil {
		return Use{}, err
	}

	return use, nil
}

// statsRow is the CPU percent and the used and limit bytes of one row; `--` reads 0.
func statsRow(cpu, mem string) (pct float64, used, limit int64, err error) {
	if cpu = strings.TrimSpace(cpu); cpu != "" && cpu != noValue {
		if pct, err = strconv.ParseFloat(strings.TrimSuffix(cpu, "%"), 64); err != nil {
			return 0, 0, 0, fmt.Errorf("CPUPerc %q: %w", cpu, err)
		}
	}

	u, l, _ := strings.Cut(mem, sizeSplit)

	if used, err = sizeOf(u, binaryUnits()); err != nil {
		return 0, 0, 0, fmt.Errorf("MemUsage %q: %w", mem, err)
	}

	if limit, err = sizeOf(l, binaryUnits()); err != nil {
		return 0, 0, 0, fmt.Errorf("MemUsage %q: %w", mem, err)
	}

	return pct, used, limit, nil
}

func binaryUnits() map[string]float64 {
	return map[string]float64{"b": 1, "kib": kibi, "mib": kibi * kibi, "gib": kibi * kibi * kibi, "tib": kibi * kibi * kibi * kibi}
}

func decimalUnits() map[string]float64 {
	return map[string]float64{"b": 1, "kb": kilo, "mb": kilo * kilo, "gb": kilo * kilo * kilo, "tb": kilo * kilo * kilo * kilo}
}

// sizeOf is the bytes of `435.6MiB` in the given units; an empty or `--` size is 0.
func sizeOf(s string, units map[string]float64) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == noValue {
		return 0, nil
	}

	end := strings.IndexFunc(s, func(r rune) bool { return !unicode.IsDigit(r) && r != '.' })
	if end <= 0 {
		return 0, fmt.Errorf("%w: size %q", ErrReply, s)
	}

	n, err := strconv.ParseFloat(s[:end], 64)
	if err != nil {
		return 0, fmt.Errorf("size %q: %w", s, err)
	}

	mult, ok := units[strings.ToLower(strings.TrimSpace(s[end:]))]
	if !ok {
		return 0, fmt.Errorf("%w: size unit in %q", ErrReply, s)
	}

	return int64(math.Round(n * mult)), nil
}

// ParseDisk reads the lines of `docker system df --format json`.
func ParseDisk(data []byte) ([]DiskRow, error) {
	var rows []DiskRow

	err := lines(data, func(line []byte) error {
		var r struct{ Type, Size, Reclaimable, Active, TotalCount string }

		if err := decode(line, &r); err != nil {
			return err
		}

		if r.Type == "" {
			return fmt.Errorf("%w: Type", errNoField)
		}

		row, err := diskRow(r.Type, r.Size, r.Reclaimable, r.Active, r.TotalCount)
		if err != nil {
			return err
		}

		rows = append(rows, row)

		return nil
	})
	if err != nil {
		return nil, err
	}

	return rows, nil
}

func diskRow(typ, size, reclaimable, active, total string) (DiskRow, error) {
	row := DiskRow{Type: typ}

	var err error

	if row.Size, err = sizeOf(size, decimalUnits()); err != nil {
		return row, err
	}

	bytes, pct, hasPct := strings.Cut(reclaimable, " (")
	if row.Reclaimable, err = sizeOf(bytes, decimalUnits()); err != nil {
		return row, err
	}

	if hasPct {
		n, perr := strconv.Atoi(strings.TrimSuffix(strings.TrimSuffix(pct, ")"), "%"))
		if perr != nil {
			return row, fmt.Errorf("reclaimable %q: %w", reclaimable, perr)
		}

		row.Percent = &n
	}

	if row.Active, err = strconv.Atoi(strings.TrimSpace(active)); err != nil {
		return row, fmt.Errorf("active %q: %w", active, err)
	}

	if row.Total, err = strconv.Atoi(strings.TrimSpace(total)); err != nil {
		return row, fmt.Errorf("total count %q: %w", total, err)
	}

	return row, nil
}

type (
	kubeMeta struct {
		Name      string `json:"name"`
		Namespace string `json:"namespace"`
	}

	kubeCond struct {
		Type   string `json:"type"`
		Status string `json:"status"`
	}

	kubePod struct {
		Metadata kubeMeta `json:"metadata"`
		Status   struct {
			Phase      string     `json:"phase"`
			Conditions []kubeCond `json:"conditions"`
		} `json:"status"`
	}
)

// notReady says the pod is not serving: a finished pod is neither ready nor counted as not ready.
func (p *kubePod) notReady() bool {
	if p.Status.Phase == podSucceeded {
		return false
	}

	if p.Status.Phase != podRunning {
		return true
	}

	return !slices.ContainsFunc(p.Status.Conditions, func(c kubeCond) bool {
		return c.Type == condReady && c.Status == condTrue
	})
}

// ParseNamespaces reads `kubectl get namespaces -o json` and `get pods -A -o json` into the namespaces outside system,
// by name, each with its pods; a namespace with none stays.
func ParseNamespaces(namespaces, pods []byte, system []string) ([]Namespace, error) {
	var (
		nsList  struct{ Items []struct{ Metadata kubeMeta } }
		podList struct{ Items []kubePod }
	)

	if err := decode(namespaces, &nsList); err != nil {
		return nil, fmt.Errorf("%w: namespaces: %w", ErrReply, err)
	}

	if err := decode(pods, &podList); err != nil {
		return nil, fmt.Errorf("%w: pods: %w", ErrReply, err)
	}

	byName := map[string]*Namespace{}

	var out []*Namespace

	for i := range nsList.Items {
		name := nsList.Items[i].Metadata.Name
		if name == "" || slices.Contains(system, name) {
			continue
		}

		n := &Namespace{Name: name}
		byName[name] = n
		out = append(out, n)
	}

	for i := range podList.Items {
		p := &podList.Items[i]

		n, ok := byName[p.Metadata.Namespace]
		if !ok {
			continue
		}

		n.Pods++

		if p.notReady() {
			n.NotReady++
		}
	}

	slices.SortFunc(out, func(a, b *Namespace) int { return strings.Compare(a.Name, b.Name) })

	list := make([]Namespace, len(out))
	for i, n := range out {
		list[i] = *n
	}

	return list, nil
}
