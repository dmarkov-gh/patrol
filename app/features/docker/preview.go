//go:build preview

//nolint:mnd,goconst // canned fixture data for the dev page
package docker

import (
	"context"

	"patrol/sdk"
)

// Preview is the module's sections with fixture views, as of now, for the page's preview.
func Preview(now int64) []sdk.BoardSection {
	secs := Declaration().Sections
	views := map[string]any{KeyPower: previewPower(now), KeyUsage: previewUsage(now), KeyDisk: previewDisk(now)}

	for i := range secs {
		v := views[secs[i].Key]
		secs[i].Build = func(context.Context) (any, error) { return v, nil }
	}

	return secs
}

// previewPower: both switches on, docker up and needed by a task and the kind cluster, the cluster up for two devkubes.
func previewPower(now int64) *PowerView {
	return &PowerView{Units: []PowerUnit{
		{Name: "docker", On: true, By: "user", At: now - 3600, Managed: true, Needs: []string{"DEMO-101", "kind"}, Idle: 1800, Containers: 3},
		{Name: "kind", On: true, By: "user", At: now - 3600, Cluster: "dev", Managed: true,
			Needs: []string{"devkube pictures", "devkube posters"}, Idle: 600, NodesUp: 2, Nodes: 2},
	}}
}

// previewUsage has foreign containers running, a stopped one and a not-ready pod.
func previewUsage(now int64) *DockerUsageView {
	const (
		mib = int64(1) << 20
		gib = int64(1) << 30
	)

	return &DockerUsageView{
		Up: true, At: now - 40, Running: 4, Stopped: 1,
		Foreign: []ContainerRow{
			{Name: "legacy-control-plane", Image: "kindest/node:v1.35.1", Cluster: "legacy", Since: now - 14*86400},
			{Name: "mock-redis", Image: "redis:7.4", Since: now - 3*86400},
		},
		Own: []ContainerRow{{Name: "quirky_hopper", Image: "golang:1.26", Run: "copy-4821", Since: now - 900}},
		CPU: 4.1, Mem: 545 * mib, MemLimit: 12 * gib, KindCPU: 4.1, KindMem: 545 * mib, KindNodes: 2,
		Namespaces: NamespacesView{State: "up", Rows: []NamespaceRow{
			{Name: "gate", Pods: 3}, {Name: "lesson-reconciliation-sandbox-eu-central", Pods: 4}, {Name: "monitoring", Pods: 7, NotReady: 2},
			{Name: "pictures", Pods: 6}, {Name: "posters", Pods: 5, NotReady: 1}, {Name: "scratch"},
		}},
	}
}

// previewDisk has reclaimable space in each type, a build cache's without a percent.
func previewDisk(now int64) *DockerDiskView {
	const (
		mb = int64(1_000_000)
		gb = int64(1_000_000_000)
	)

	return &DockerDiskView{Up: true, At: now - 720, Rows: []DiskRow{
		{Type: "Images", Size: 18*gb + 700*mb, Reclaimable: 15*gb + 200*mb, Percent: new(80), Active: 2, Total: 35},
		{Type: "Containers", Size: 4*mb + 300_000, Reclaimable: 233_500, Percent: new(5), Active: 2, Total: 3},
		{Type: "Local Volumes", Size: 17*gb + 900*mb, Percent: new(0), Active: 2, Total: 2},
		{Type: "Build Cache", Size: 15*gb + 830*mb, Reclaimable: 9*gb + 700*mb, Total: 426},
	}}
}
