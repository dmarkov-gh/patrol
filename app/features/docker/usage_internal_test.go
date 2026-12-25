package docker

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	usageNodes = "dev-worker\tworker\trunning\ndev-control-plane\tcontrol-plane\trunning\n"

	usageStats = `{"CPUPerc":"1.50%","Container":"aaaa","MemUsage":"100MiB / 8GiB","Name":"dev-control-plane"}
{"CPUPerc":"2.50%","Container":"bbbb","MemUsage":"50MiB / 8GiB","Name":"hand-redis"}
`

	usageDF = `{"Active":"2","Reclaimable":"15.15GB (80%)","Size":"18.73GB","TotalCount":"35","Type":"Images"}
{"Active":"0","Reclaimable":"9.72GB","Size":"15.83GB","TotalCount":"426","Type":"Build Cache"}
`

	usageNamespaces = `{"items":[{"metadata":{"name":"kube-system"}},{"metadata":{"name":"pictures"}},{"metadata":{"name":"empty"}}]}`

	usagePods = `{"items":[
 {"metadata":{"namespace":"kube-system","name":"dns"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
 {"metadata":{"namespace":"pictures","name":"api"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
 {"metadata":{"namespace":"pictures","name":"job"},"status":{"phase":"Succeeded"}},
 {"metadata":{"namespace":"pictures","name":"web"},"status":{"phase":"Pending"}}]}`
)

func usagePs() string {
	return psLine("aaaa", "dev-control-plane", "running", "io.x-k8s.kind.cluster=dev,io.x-k8s.kind.role=control-plane") +
		psLine("bbbb", "hand-redis", "running", "") +
		psLine("cccc", "make-tests", "running", "dev.patrol.make=1,patrol.make.run=copy-1") +
		psLine("dddd", "old-job", "exited", "")
}

func psLine(id, name, state, labels string) string {
	return fmt.Sprintf(`{"ID":%q,"Image":"img:1","Labels":%q,"Names":%q,"State":%q,"CreatedAt":"2026-10-21 12:42:53 +0000 UTC"}`+"\n",
		id, labels, name, state)
}

// psRow is a running container named by its id.
func psRow(id, labels string) string { return psLine(id, id, "running", labels) }

func TestSweepOrphans(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, false, nil)

	const made = "dev.patrol.make=1,patrol.make.run="

	r.f.set(func(f *fakeDocker) {
		f.up = true
		f.ps = psRow("dead", made+"dead") + psRow("live", made+"live") + psRow("hand", "patrol.make.run=dead") +
			psRow("norun", "dev.patrol.make=1") + psRow("node", "io.x-k8s.kind.cluster=other,"+made+"dead") +
			psLine("done", "done", "exited", made+"dead")
	})

	locks := filepath.Join(r.h.work, "shared", "make", ".locks")
	noErr(t, os.MkdirAll(locks, 0o700))

	held, err := os.Create(filepath.Join(locks, "live"))
	noErr(t, err)
	t.Cleanup(func() { _ = held.Close() })
	noErr(t, syscall.Flock(int(held.Fd()), syscall.LOCK_EX))

	now := time.Now()
	r.d.sweepOrphans(t.Context(), now)
	r.d.sweepOrphans(t.Context(), now.Add(orphanGrace-time.Second))

	kills := func() []string {
		return slices.DeleteFunc(slices.Clone(r.f.calls), func(c string) bool { return !strings.HasPrefix(c, "docker kill") })
	}

	same(t, "kills within the grace", len(kills()), 0)

	r.d.sweepOrphans(t.Context(), now.Add(orphanGrace))

	same(t, "kills", kills(), []string{"docker kill dead"})
	same(t, "problem", r.h.problem(orphanKey), "")
}

// usageDocker answers what the usage jobs run; a prefix in fail makes the calls that start with it fail.
type usageDocker struct {
	mu                             sync.Mutex
	calls                          []string
	up                             bool
	nodes, ps, stats, df, ns, pods string
	fail                           map[string]bool
	// hang is a prefix whose calls block until their ctx ends.
	hang string
}

func (f *usageDocker) exec(ctx context.Context, argv []string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	line := strings.Join(argv, " ")
	f.calls = append(f.calls, line)

	if f.hang != "" && strings.HasPrefix(line, f.hang) {
		<-ctx.Done()

		return nil, ctx.Err()
	}

	for prefix := range f.fail {
		if strings.HasPrefix(line, prefix) {
			return nil, errExec
		}
	}

	replies := map[string]string{
		"docker ps -a --no-trunc":                   f.ps,
		"docker ps -a --filter":                     f.nodes,
		"docker stats":                              f.stats,
		"docker system df":                          f.df,
		"kubectl --context kind-dev get namespaces": f.ns,
		"kubectl --context kind-dev get pods":       f.pods,
	}

	if line == "docker info" && !f.up {
		return nil, errExec
	}

	for prefix, reply := range replies {
		if strings.HasPrefix(line, prefix) {
			return []byte(reply), nil
		}
	}

	return nil, nil
}

// ran counts the calls that start with prefix.
func (f *usageDocker) ran(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	n := 0

	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}

	return n
}

// usageRig has docker managed with the switch on, and a kind cluster dev when kind.
func usageRig(t *testing.T, kind bool) (*rig, *usageDocker) {
	t.Helper()

	r := standbyRig(t, kind, nil)

	f := &usageDocker{up: true, nodes: usageNodes, ps: usagePs(), stats: usageStats, df: usageDF, ns: usageNamespaces, pods: usagePods,
		fail: map[string]bool{}}
	r.d.c.Exec = f.exec
	r.f.set(func(checked *fakeDocker) { checked.up, checked.kind = true, usageNodes })

	for _, feature := range []string{featDocker, featKind} {
		noErr(t, r.d.powerStore().Set(t.Context(), feature, true, "test"))
	}

	return r, f
}

// dockerDown sets docker and kind not ready, as the checks derive it.
func dockerDown(r *rig) {
	r.h.setReady(featDocker, false)
	r.h.setReady(featKind, false)
}

func runJob(t *testing.T, job func(context.Context) error) {
	t.Helper()

	if err := job(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()

	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: got %+v, want %+v", what, got, want)
	}
}

func usageViews(r *rig) (usage *DockerUsageView, disk *DockerDiskView, problems map[string]string) {
	r.h.mu.Lock()
	defer r.h.mu.Unlock()

	return r.d.usageView(), r.d.diskView(), maps.Clone(r.h.problems)
}

func TestRefreshUsage(t *testing.T) {
	t.Parallel()

	r, f := usageRig(t, true)
	runJob(t, r.d.refreshUsage)

	v, _, problems := usageViews(r)
	if v == nil || !v.Up || len(problems) != 0 {
		t.Fatalf("view %+v, problems %v", v, problems)
	}

	// A node of the managed cluster and a make container are patrol's.
	same(t, "counts", [2]int{v.Running, v.Stopped}, [2]int{3, 1})
	same(t, "foreign", v.Foreign, []ContainerRow{{Name: "hand-redis", Image: "img:1", Since: 1792586573}})
	same(t, "own", v.Own, []ContainerRow{{Name: "make-tests", Image: "img:1", Run: "copy-1", Since: 1792586573}})
	same(t, "use", [6]int64{int64(v.CPU * 10), int64(v.KindCPU * 10), v.Mem, v.KindMem, int64(v.KindNodes), v.MemLimit},
		[6]int64{40, 15, 150 << 20, 100 << 20, 1, 8 << 30})
	same(t, "namespaces", v.Namespaces,
		NamespacesView{State: "up", Rows: []NamespaceRow{{Name: "empty"}, {Name: "pictures", Pods: 3, NotReady: 1}}})
	same(t, "calls", [2]int{f.ran("docker ps -a --no-trunc --format json"), f.ran("docker stats --no-stream --format json")}, [2]int{1, 1})

	if r.h.pushes == 0 {
		t.Error("the page was not pushed the new view")
	}
}

func TestRefreshUsageDockerDown(t *testing.T) {
	t.Parallel()

	r, f := usageRig(t, true)
	runJob(t, r.d.refreshUsage)

	f.up, f.calls = false, nil

	dockerDown(r)
	runJob(t, r.d.refreshUsage)

	v, _, problems := usageViews(r)
	if v == nil {
		t.Fatal("no view")
	}

	// Docker down leaves no number of the last read.
	same(t, "view", *v, DockerUsageView{At: v.At, Namespaces: NamespacesView{State: "down"}})
	same(t, "problems and calls", [2]int{len(problems), len(f.calls)}, [2]int{0, 0})
}

func TestRefreshUsageKindDown(t *testing.T) {
	t.Parallel()

	r, f := usageRig(t, true)
	f.nodes = "dev-worker\tworker\texited\ndev-control-plane\tcontrol-plane\texited\n"

	r.h.setReady(featKind, false)
	runJob(t, r.d.refreshUsage)

	v, _, _ := usageViews(r)
	if v == nil {
		t.Fatal("no view")
	}

	same(t, "view", [2]any{v.Up, v.Namespaces}, [2]any{true, NamespacesView{State: "down"}})
	same(t, "kubectl calls", f.ran("kubectl"), 0)
	same(t, "containers still read", v.Running, 3)
}

func TestRefreshUsageKindUnmanaged(t *testing.T) {
	t.Parallel()

	r, f := usageRig(t, false)
	runJob(t, r.d.refreshUsage)

	v, _, _ := usageViews(r)
	if v == nil {
		t.Fatal("no view")
	}

	same(t, "state", v.Namespaces, NamespacesView{State: "unmanaged"})
	same(t, "kind calls", [2]int{f.ran("kubectl"), f.ran("docker ps -a --filter")}, [2]int{0, 0})

	dockerDown(r)
	runJob(t, r.d.refreshUsage)

	v, _, _ = usageViews(r)
	same(t, "docker down", [2]any{v.Up, v.Namespaces.State}, [2]any{false, "unmanaged"})
}

func TestRefreshUsageFailures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		fail  string
		spoil func(*usageDocker)
		check func(*DockerUsageView) string
	}{
		{"ps fails", "docker ps -a --no-trunc", nil, func(v *DockerUsageView) string { return v.Error }},
		{"ps malformed", "", func(f *usageDocker) { f.ps = "{\n" }, func(v *DockerUsageView) string { return v.Error }},
		{"stats fail", "docker stats", nil, func(v *DockerUsageView) string { return v.UseError }},
		{"stats malformed", "", func(f *usageDocker) { f.stats = "nope\n" }, func(v *DockerUsageView) string { return v.UseError }},
		{"namespaces fail", "kubectl --context kind-dev get namespaces", nil, func(v *DockerUsageView) string { return v.Namespaces.Error }},
		{"pods fail", "kubectl --context kind-dev get pods", nil, func(v *DockerUsageView) string { return v.Namespaces.Error }},
		{"pods malformed", "", func(f *usageDocker) { f.pods = "nope" }, func(v *DockerUsageView) string { return v.Namespaces.Error }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, f := usageRig(t, true)

			if tc.fail != "" {
				f.fail[tc.fail] = true
			}

			if tc.spoil != nil {
				tc.spoil(f)
			}

			runJob(t, r.d.refreshUsage)

			v, _, problems := usageViews(r)
			if tc.check(v) == "" || problems[usageKey] == "" {
				t.Fatalf("view %+v, problems %v: the failure shows on the panel and in Problems", v, problems)
			}

			delete(f.fail, tc.fail)
			f.ps, f.stats, f.pods = usagePs(), usageStats, usagePods

			runJob(t, r.d.refreshUsage)

			if v, _, problems = usageViews(r); tc.check(v) != "" || len(problems) != 0 {
				t.Errorf("a good read leaves view %+v, problems %v", v, problems)
			}
		})
	}

	t.Run("timed out while the checks fail", func(t *testing.T) {
		t.Parallel()

		r, f := usageRig(t, true)
		r.f.set(func(checked *fakeDocker) { checked.up = false })
		f.fail["docker"], f.fail["kubectl"] = true, true

		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		noErr(t, r.d.refreshUsage(ctx))
		noErr(t, r.d.refreshDisk(ctx))

		v, disk, problems := usageViews(r)
		same(t, "errors on the panel (usage, disk) and in Problems (usage, disk)",
			[4]bool{v.Error != "", disk.Error != "", problems[usageKey] != "", problems[diskKey] != ""},
			[4]bool{true, true, true, true})
	})
}

func TestRefreshUsageHungRead(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, hang, key string
		job             func(*Docker) func(context.Context) error
	}{
		{"usage", "docker ps -a --no-trunc", usageKey, func(d *Docker) func(context.Context) error { return d.refreshUsage }},
		{"disk", "docker system df", diskKey, func(d *Docker) func(context.Context) error { return d.refreshDisk }},
	} {
		for _, up := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, docker up %t", tc.name, up), func(t *testing.T) {
				t.Parallel()

				r, f := usageRig(t, false)
				r.f.set(func(checked *fakeDocker) { checked.up = up })
				f.hang = tc.hang

				run := func() {
					ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
					defer cancel()

					noErr(t, tc.job(r.d)(ctx))
				}

				run()

				// The first disk timeout in a row is silent.
				if tc.key == diskKey && up {
					_, disk, problems := usageViews(r)
					if disk != nil || len(problems) != 0 {
						t.Fatalf("first timeout: disk %+v, problems %v", disk, problems)
					}

					run()
				}

				usage, disk, problems := usageViews(r)

				var shownUp bool

				var shownErr string

				if tc.key == usageKey {
					shownUp, shownErr = usage.Up, usage.Error
				} else {
					shownUp, shownErr = disk.Up, disk.Error
				}

				same(t, "up, error on the panel and in Problems", [3]bool{shownUp, shownErr != "", problems[tc.key] != ""},
					[3]bool{up, up, up})
			})
		}
	}
}

func TestRefreshUsageStoppedMidRead(t *testing.T) {
	t.Parallel()

	const namespaces = "kubectl --context kind-dev get namespaces"

	kindDown := func(r *rig, f *usageDocker) {
		r.f.set(func(checked *fakeDocker) { checked.kind = strings.ReplaceAll(usageNodes, "running", "exited") })
		f.fail[namespaces] = true
	}

	tests := []struct {
		name       string
		stop       func(*rig, *usageDocker)
		dockerDown bool
	}{
		{"docker goes down", func(r *rig, f *usageDocker) {
			r.f.set(func(checked *fakeDocker) { checked.up = false })
			f.fail["docker"], f.fail["kubectl"] = true, true
		}, true},
		{"docker going asleep while its checks pass", func(r *rig, f *usageDocker) {
			r.d.markGoingAsleep(featDocker, time.Now())

			f.fail["docker"] = true
		}, true},
		{"kind goes down", kindDown, false},
		{"kind going asleep while its checks pass", func(r *rig, f *usageDocker) {
			r.d.markGoingAsleep(featKind, time.Now())

			f.fail[namespaces] = true
		}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			r, f := usageRig(t, true)
			_, err := r.h.reg.Run(t.Context(), time.Now(), true)
			noErr(t, err)

			tc.stop(r, f)
			r.h.Failf(t.Context(), usageKey, "an earlier failure")
			runJob(t, r.d.refreshUsage)

			v, _, problems := usageViews(r)
			same(t, "problems", len(problems), 0)
			r.h.mu.Lock()
			applied := r.h.applied
			r.h.mu.Unlock()
			same(t, "checks applied", applied > 0, true)

			if !tc.dockerDown {
				same(t, "namespaces", v.Namespaces, NamespacesView{State: "down"})
				same(t, "containers kept", [2]any{v.Up, v.Running}, [2]any{true, 3})

				return
			}

			same(t, "usage", *v, DockerUsageView{At: v.At, Namespaces: NamespacesView{State: "down"}})

			r.h.Failf(t.Context(), diskKey, "an earlier failure")
			runJob(t, r.d.refreshDisk)

			_, disk, problems := usageViews(r)
			same(t, "disk", *disk, DockerDiskView{At: disk.At})
			same(t, "problems after disk", len(problems), 0)
		})
	}
}

func TestRefreshDisk(t *testing.T) {
	t.Parallel()

	r, _ := usageRig(t, true)
	runJob(t, r.d.refreshDisk)

	_, d, problems := usageViews(r)
	if d == nil || !d.Up || d.Error != "" || len(problems) != 0 {
		t.Fatalf("disk %+v, problems %v", d, problems)
	}

	pct := 80
	same(t, "rows", d.Rows, []DiskRow{
		{Type: "Images", Size: 18_730_000_000, Reclaimable: 15_150_000_000, Percent: &pct, Active: 2, Total: 35},
		{Type: "Build Cache", Size: 15_830_000_000, Reclaimable: 9_720_000_000, Total: 426},
	})
}

func TestRefreshDiskDockerDown(t *testing.T) {
	t.Parallel()

	r, f := usageRig(t, true)
	runJob(t, r.d.refreshDisk)

	f.up, f.calls = false, nil

	dockerDown(r)
	runJob(t, r.d.refreshDisk)

	_, d, _ := usageViews(r)
	if d == nil {
		t.Fatal("no view")
	}

	same(t, "view", *d, DockerDiskView{At: d.At})
	same(t, "calls", len(f.calls), 0)
}

func TestRefreshDiskTimeoutReset(t *testing.T) {
	t.Parallel()

	r, f := usageRig(t, false)

	for _, hang := range []string{"docker system df", "", "docker system df"} {
		f.hang = hang

		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		noErr(t, r.d.refreshDisk(ctx))
		cancel()
	}

	_, d, problems := usageViews(r)
	if d == nil || d.Error != "" || d.Rows == nil || len(problems) != 0 {
		t.Errorf("disk %+v, problems %v: the good read stays", d, problems)
	}
}

func TestRefreshDiskFailures(t *testing.T) {
	t.Parallel()

	for name, edit := range map[string]func(*usageDocker){
		"call fails": func(f *usageDocker) { f.fail["docker system df"] = true },
		"malformed":  func(f *usageDocker) { f.df = "{\"Type\":\n" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			r, f := usageRig(t, true)
			edit(f)
			runJob(t, r.d.refreshDisk)

			_, d, problems := usageViews(r)
			if d == nil || d.Error == "" || d.Rows != nil || problems[diskKey] == "" {
				t.Errorf("disk %+v, problems %v", d, problems)
			}
		})
	}
}

func TestUsageLeavesIdleClocks(t *testing.T) {
	t.Parallel()

	r, f := usageRig(t, true)
	store := r.d.powerStore()
	names := []string{featDocker, featKind}

	before, err := store.Rows(t.Context(), names)
	if err != nil {
		t.Fatal(err)
	}

	f.fail["docker stats"] = true

	for range 2 {
		runJob(t, r.d.refreshUsage)
		runJob(t, r.d.refreshDisk)
	}

	after, err := store.Rows(t.Context(), names)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(before, after) {
		t.Errorf("rows changed from %+v to %+v", before, after)
	}

	if f.ran("vm ") != 0 || f.ran("docker start") != 0 || f.ran("docker stop") != 0 {
		t.Errorf("the jobs moved a unit: %v", f.calls)
	}
}

func TestSectionsServeTheLastViews(t *testing.T) {
	t.Parallel()

	r, _ := usageRig(t, true)
	m := r.d.Module()

	for _, s := range m.Sections {
		if v, err := s.Build(t.Context()); err != nil || !isNil(v) {
			t.Errorf("section %s before any run: %v, %v, want no view", s.Key, v, err)
		}
	}

	runJob(t, r.d.refreshUsage)
	runJob(t, r.d.refreshDisk)
	r.refreshPower(t)

	for _, s := range m.Sections {
		if v, err := s.Build(t.Context()); err != nil || isNil(v) {
			t.Errorf("section %s after the runs: %v, %v, want its view", s.Key, v, err)
		}
	}
}

func isNil(v any) bool {
	if v == nil {
		return true
	}

	rv := reflect.ValueOf(v)

	return rv.Kind() == reflect.Pointer && rv.IsNil()
}

func TestUsageAndDiskPushOwnKeys(t *testing.T) {
	t.Parallel()

	r := standbyRig(t, false, nil)

	r.d.setUsage(&DockerUsageView{})
	r.d.setDisk(&DockerDiskView{})

	if got := r.h.pushed; !reflect.DeepEqual(got, [][]string{{KeyUsage}, {KeyDisk}}) {
		t.Errorf("pushes %v, want docker_usage then docker_disk", got)
	}
}
