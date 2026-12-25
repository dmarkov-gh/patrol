package standby

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
)

const (
	makeLabel = "dev.patrol.make"
	idTools   = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	idPlane   = "b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2b2"
	idWorker  = "c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3c3"
	idMake    = "1111111111111111111111111111111111111111111111111111111111111111"
	idHand    = "2222222222222222222222222222222222222222222222222222222222222222"
	idOther   = "3333333333333333333333333333333333333333333333333333333333333333"
)

// psLine is a row shaped as `docker ps -a --no-trunc --format json` prints it.
func psLine(id, name, image, state, labels string) string {
	return fmt.Sprintf(`{"Command":"\"entrypoint\"","CreatedAt":"2026-10-21 12:42:53 +0000 UTC","HealthStatus":"none","ID":%q,`+
		`"Image":%q,"Labels":%q,"LocalVolumes":"0","Mounts":"/repos/app","Names":%q,"Networks":"bridge",`+
		`"Platform":{"architecture":"arm64","os":"linux"},"Ports":"","RunningFor":"2 weeks ago","Size":"0B","State":%q,`+
		`"Status":"Up Less than a second"}`+"\n", id, image, labels, name, state)
}

func psFixture() string {
	return psLine(idTools, "tools-watch", "registry.example/node-builder:1", "exited", "") +
		psLine(idPlane, "dev-control-plane", "kindest/node:v1.35.1", "running", "io.x-k8s.kind.cluster=dev,io.x-k8s.kind.role=control-plane") +
		psLine(idWorker, "dev-worker", "kindest/node:v1.35.1", "running", "io.x-k8s.kind.cluster=dev,io.x-k8s.kind.role=worker") +
		psLine(idMake, "make-tests", "golang:1", "running", "com.example.team=back,dev.patrol.make=1,patrol.make.run=copy-1") +
		psLine(idHand, "hand-redis", "redis:7.4", "running", "") +
		psLine(idOther, "legacy-control-plane", "kindest/node:v1.35.1", "running", "io.x-k8s.kind.cluster=legacy,io.x-k8s.kind.role=control-plane")
}

const statsFixture = `{"BlockIO":"885MB / 10.1MB","CPUPerc":"1.70%","Container":"` + idPlane + `","ID":"b2b2b2b2b2b2","MemPerc":"3.62%","MemUsage":"435.6MiB / 11.74GiB","Name":"dev-control-plane","NetIO":"105kB / 361kB","PIDs":"204"}
{"BlockIO":"316MB / 1.82MB","CPUPerc":"2.44%","Container":"` + idWorker + `","ID":"c3c3c3c3c3c3","MemPerc":"0.91%","MemUsage":"109MiB / 11.74GiB","Name":"dev-worker","NetIO":"322kB / 97.8kB","PIDs":"66"}
{"BlockIO":"0B / 0B","CPUPerc":"0.50%","Container":"` + idHand + `","ID":"222222222222","MemPerc":"0.10%","MemUsage":"12KiB / 11.74GiB","Name":"hand-redis","NetIO":"0B / 0B","PIDs":"3"}
{"BlockIO":"0B / 0B","CPUPerc":"--","Container":"` + idMake + `","ID":"111111111111","MemPerc":"--","MemUsage":"-- / --","Name":"make-tests","NetIO":"--","PIDs":"--"}
`

const dfFixture = `{"Active":"2","Reclaimable":"15.15GB (80%)","Size":"18.73GB","TotalCount":"35","Type":"Images"}
{"Active":"2","Reclaimable":"233.5kB (5%)","Size":"4.346MB","TotalCount":"3","Type":"Containers"}
{"Active":"2","Reclaimable":"0B (0%)","Size":"17.92GB","TotalCount":"2","Type":"Local Volumes"}
{"Active":"0","Reclaimable":"9.72GB","Size":"15.83GB","TotalCount":"426","Type":"Build Cache"}
`

func byName(list []Container) map[string]Container {
	m := map[string]Container{}
	for _, c := range list {
		m[c.Name] = c
	}

	return m
}

func TestParseContainers(t *testing.T) {
	t.Parallel()

	managed := Owner{Cluster: "dev", Label: makeLabel}

	tests := []struct {
		name  string
		owner Owner
		want  map[string][3]bool // running, mine, kind
	}{
		{"managed cluster", managed, map[string][3]bool{
			"tools-watch": {false, false, false}, "dev-control-plane": {true, true, true}, "dev-worker": {true, true, true},
			"make-tests": {true, true, false}, "hand-redis": {true, false, false}, "legacy-control-plane": {true, false, false},
		}},
		{"unmanaged kind", Owner{Label: makeLabel}, map[string][3]bool{
			"tools-watch": {false, false, false}, "dev-control-plane": {true, false, false}, "dev-worker": {true, false, false},
			"make-tests": {true, true, false}, "hand-redis": {true, false, false}, "legacy-control-plane": {true, false, false},
		}},
		{"no label key", Owner{Cluster: "dev"}, map[string][3]bool{
			"tools-watch": {false, false, false}, "dev-control-plane": {true, true, true}, "dev-worker": {true, true, true},
			"make-tests": {true, false, false}, "hand-redis": {true, false, false}, "legacy-control-plane": {true, false, false},
		}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			list, err := ParseContainers([]byte(psFixture()), tc.owner)
			if err != nil {
				t.Fatal(err)
			}

			got := byName(list)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d containers, want %d", len(got), len(tc.want))
			}

			for name, w := range tc.want {
				c := got[name]
				if [3]bool{c.Running, c.Mine, c.Kind} != w {
					t.Errorf("%s: running, mine, kind = %v, want %v", name, [3]bool{c.Running, c.Mine, c.Kind}, w)
				}
			}
		})
	}
}

func TestParseContainersFields(t *testing.T) {
	t.Parallel()

	list, err := ParseContainers([]byte(psFixture()), Owner{Cluster: "dev", Label: makeLabel})
	if err != nil {
		t.Fatal(err)
	}

	c := byName(list)["legacy-control-plane"]
	if c.ID != idOther || c.Image != "kindest/node:v1.35.1" || c.State != "running" || c.Cluster != "legacy" {
		t.Errorf("got %+v", c)
	}

	if c.Created != 1792586573 { // 2026-10-21 12:42:53 UTC
		t.Errorf("created %d", c.Created)
	}

	if got := byName(list)["make-tests"].Run; got != "copy-1" {
		t.Errorf("run = %q", got)
	}
}

func TestParseLabels(t *testing.T) {
	t.Parallel()

	got := parseLabels("a=1,b=x,y,z,c=")
	want := map[string]string{"a": "1", "b": "x,y,z", "c": ""}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestParseContainersMalformed(t *testing.T) {
	t.Parallel()

	for name, data := range map[string]string{
		"broken json": psLine(idHand, "a", "i", "running", "") + "{\"ID\": \"x\",\n",
		"stray brace": "}\n",
		"no id":       `{"Names":"a","State":"running"}` + "\n",
	} {
		if _, err := ParseContainers([]byte(data), Owner{}); !errors.Is(err, ErrReply) {
			t.Errorf("%s: got %v, want ErrReply", name, err)
		}
	}

	_, err := ParseContainers([]byte(psLine(idHand, "a", "i", "running", "")+"nope\n"), Owner{})
	if err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("error %v does not name line 2", err)
	}

	if list, err := ParseContainers(nil, Owner{}); err != nil || len(list) != 0 {
		t.Errorf("empty reply: %v, %v", list, err)
	}
}

func TestParseStats(t *testing.T) {
	t.Parallel()

	list, err := ParseContainers([]byte(psFixture()), Owner{Cluster: "dev", Label: makeLabel})
	if err != nil {
		t.Fatal(err)
	}

	use, err := ParseStats([]byte(statsFixture), list)
	if err != nil {
		t.Fatal(err)
	}

	const mib = int64(1) << 20

	kindMem := int64(math.Round(435.6*float64(mib))) + 109*mib

	want := Use{
		CPU: 1.70 + 2.44 + 0.50, Mem: kindMem + 12<<10, MemLimit: int64(math.Round(11.74 * float64(int64(1)<<30))),
		KindCPU: 1.70 + 2.44, KindMem: kindMem, KindNodes: 2,
	}
	if math.Abs(use.CPU-want.CPU) > 1e-9 || math.Abs(use.KindCPU-want.KindCPU) > 1e-9 {
		t.Errorf("cpu %v, kind %v, want %v, %v", use.CPU, use.KindCPU, want.CPU, want.KindCPU)
	}

	use.CPU, use.KindCPU, want.CPU, want.KindCPU = 0, 0, 0, 0

	if use != want {
		t.Errorf("got %+v, want %+v", use, want)
	}
}

func TestParseStatsJoin(t *testing.T) {
	t.Parallel()

	list := []Container{{ID: idPlane, Kind: true, Running: true}, {ID: idPlane[:12], Kind: true, Running: true}}
	row := `{"Container":"` + idPlane + `","CPUPerc":"1.00%","MemUsage":"1MiB / 2MiB"}` + "\n" +
		`{"Container":"` + idPlane[:12] + `0","CPUPerc":"2.00%","MemUsage":"2MiB / 2MiB"}` + "\n" +
		`{"Container":"ffff","CPUPerc":"4.00%","MemUsage":"4MiB / 2MiB"}` + "\n"

	use, err := ParseStats([]byte(row), list)
	if err != nil {
		t.Fatal(err)
	}

	if use.KindCPU != 1 || use.KindMem != 1<<20 {
		t.Errorf("kind share %v %d: only the full ID joins", use.KindCPU, use.KindMem)
	}

	if use.CPU != 7 || use.Mem != 7<<20 {
		t.Errorf("total %v %d: an unmatched row counts in the total", use.CPU, use.Mem)
	}
}

func TestParseStatsMalformed(t *testing.T) {
	t.Parallel()

	for name, data := range map[string]string{
		"broken json": "{\"Container\":\n",
		"no id":       `{"CPUPerc":"1%"}` + "\n",
		"bad percent": `{"Container":"a","CPUPerc":"x%","MemUsage":"1MiB / 2MiB"}` + "\n",
		"bad unit":    `{"Container":"a","CPUPerc":"1%","MemUsage":"1XiB / 2MiB"}` + "\n",
		"decimal":     `{"Container":"a","CPUPerc":"1%","MemUsage":"1MB / 2MB"}` + "\n",
	} {
		if _, err := ParseStats([]byte(data), nil); !errors.Is(err, ErrReply) {
			t.Errorf("%s: got %v, want ErrReply", name, err)
		}
	}
}

func TestParseDisk(t *testing.T) {
	t.Parallel()

	rows, err := ParseDisk([]byte(dfFixture))
	if err != nil {
		t.Fatal(err)
	}

	pct := func(n int) *int { return &n }
	want := []DiskRow{
		{Type: "Images", Size: 18_730_000_000, Reclaimable: 15_150_000_000, Percent: pct(80), Active: 2, Total: 35},
		{Type: "Containers", Size: 4_346_000, Reclaimable: 233_500, Percent: pct(5), Active: 2, Total: 3},
		{Type: "Local Volumes", Size: 17_920_000_000, Reclaimable: 0, Percent: pct(0), Active: 2, Total: 2},
		{Type: "Build Cache", Size: 15_830_000_000, Reclaimable: 9_720_000_000, Active: 0, Total: 426},
	}

	if !reflect.DeepEqual(rows, want) {
		t.Errorf("got %+v\nwant %+v", rows, want)
	}
}

func TestParseDiskMalformed(t *testing.T) {
	t.Parallel()

	for name, data := range map[string]string{
		"broken json": "{\"Type\":\n",
		"no type":     `{"Size":"1GB"}` + "\n",
		"bad size":    `{"Type":"a","Size":"1GiB","Reclaimable":"0B","Active":"0","TotalCount":"0"}` + "\n",
		"bad percent": `{"Type":"a","Size":"1GB","Reclaimable":"0B (x%)","Active":"0","TotalCount":"0"}` + "\n",
		"bad count":   `{"Type":"a","Size":"1GB","Reclaimable":"0B","Active":"n","TotalCount":"0"}` + "\n",
	} {
		if _, err := ParseDisk([]byte(data)); !errors.Is(err, ErrReply) {
			t.Errorf("%s: got %v, want ErrReply", name, err)
		}
	}
}

const namespacesFixture = `{"apiVersion":"v1","items":[
 {"metadata":{"name":"kube-system"}},{"metadata":{"name":"local-path-storage"}},{"metadata":{"name":"pictures"}},
 {"metadata":{"name":"batch"}},{"metadata":{"name":"empty"}},{"metadata":{"name":"default"}}],"kind":"List"}`

const podsFixture = `{"apiVersion":"v1","items":[
 {"metadata":{"namespace":"kube-system","name":"dns"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
 {"metadata":{"namespace":"pictures","name":"api"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
 {"metadata":{"namespace":"pictures","name":"worker"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"False"}]}},
 {"metadata":{"namespace":"pictures","name":"queued"},"status":{"phase":"Pending"}},
 {"metadata":{"namespace":"pictures","name":"crashed"},"status":{"phase":"Failed"}},
 {"metadata":{"namespace":"batch","name":"migrate"},"status":{"phase":"Succeeded","conditions":[{"type":"Ready","status":"False"}]}},
 {"metadata":{"namespace":"default","name":"tool"},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
 {"metadata":{"namespace":"gone","name":"orphan"},"status":{"phase":"Running"}}],"kind":"List"}`

func TestParseNamespaces(t *testing.T) {
	t.Parallel()

	system := []string{"kube-system", "kube-public", "kube-node-lease", "local-path-storage"}

	got, err := ParseNamespaces([]byte(namespacesFixture), []byte(podsFixture), system)
	if err != nil {
		t.Fatal(err)
	}

	want := []Namespace{
		{Name: "batch", Pods: 1}, {Name: "default", Pods: 1}, {Name: "empty"}, {Name: "pictures", Pods: 4, NotReady: 3},
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}

	all, err := ParseNamespaces([]byte(namespacesFixture), []byte(podsFixture), nil)
	if err != nil || len(all) != 6 {
		t.Errorf("with no system list: %d namespaces, %v", len(all), err)
	}
}

func TestParseNamespacesMalformed(t *testing.T) {
	t.Parallel()

	if _, err := ParseNamespaces([]byte(`{"items":`), []byte(podsFixture), nil); !errors.Is(err, ErrReply) {
		t.Errorf("namespaces: %v", err)
	}

	if _, err := ParseNamespaces([]byte(namespacesFixture), []byte(`nope`), nil); !errors.Is(err, ErrReply) {
		t.Errorf("pods: %v", err)
	}
}

func TestInitializeSystemNamespaces(t *testing.T) {
	t.Parallel()

	k := &Kind{Cluster: "dev"}

	if err := k.Initialize(); err != nil {
		t.Fatal(err)
	}

	if got := k.SystemNamespaces; len(got) != 4 || got[0] != "kube-system" {
		t.Errorf("default system namespaces %v", got)
	}

	k = &Kind{Cluster: "dev", SystemNamespaces: []string{}}
	_ = k.Initialize()

	if len(k.SystemNamespaces) != 0 {
		t.Errorf("an empty list is the user's: %v", k.SystemNamespaces)
	}

	c := DefaultConfig()

	c.Ps = nil
	if err := c.Validate(); !errors.Is(err, ErrConfig) {
		t.Errorf("empty ps: %v", err)
	}
}
