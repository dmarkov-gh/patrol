package standby

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	kindClusterLabel = "io.x-k8s.kind.cluster"
	kindRoleLabel    = "io.x-k8s.kind.role"
	kindControlPlane = "control-plane"
	kindNodeFormat   = `{{.Names}}` + "\t" + `{{.Label "` + kindRoleLabel + `"}}` + "\t" + `{{.State}}`
	nodeFields       = 3
)

// ErrNoCluster is a kind cluster with no node to start.
var ErrNoCluster = errors.New("no node of the kind cluster")

type node struct {
	name, role string
	running    bool
}

// nodes are the cluster's containers, found by the label kind puts on them.
func (u *Units) nodes(ctx context.Context, cluster string) ([]node, error) {
	out, err := u.probe(ctx, []string{dockerCLI, psCmd, "-a", "--filter", "label=" + kindClusterLabel + "=" + cluster,
		"--format", kindNodeFormat})
	if err != nil {
		return nil, err
	}

	var list []node

	for line := range strings.SplitSeq(string(out), "\n") {
		f := strings.Split(strings.TrimSpace(line), "\t")
		if len(f) != nodeFields || f[0] == "" {
			continue
		}

		list = append(list, node{name: f[0], role: f[1], running: f[2] == "running"})
	}

	return list, nil
}

// NodeCounts are the running and total nodes of the cluster.
func (u *Units) NodeCounts(ctx context.Context, cluster string) (running, total int, err error) {
	list, err := u.nodes(ctx, cluster)
	if err != nil {
		return 0, 0, err
	}

	for i := range list {
		if list[i].running {
			running++
		}
	}

	return running, len(list), nil
}

// byRole orders the nodes control-plane first, or last when reverse.
func byRole(list []node, reverse bool) []node {
	var first, rest []node

	for i := range list {
		if list[i].role == kindControlPlane {
			first = append(first, list[i])
		} else {
			rest = append(rest, list[i])
		}
	}

	if reverse {
		return append(rest, first...)
	}

	return append(first, rest...)
}

// StartKind starts the cluster's control-plane node, then the others.
func (u *Units) StartKind(ctx context.Context, cluster string) error {
	if cluster == "" {
		return ErrNoCluster
	}

	list, err := u.nodes(ctx, cluster)
	if err != nil {
		return err
	}

	if len(list) == 0 {
		return fmt.Errorf("%w %s", ErrNoCluster, cluster)
	}

	for _, n := range byRole(list, false) {
		if _, err = u.run(ctx, []string{dockerCLI, "start", n.name}); err != nil {
			return err
		}
	}

	return nil
}

// StopKind stops the cluster's other nodes, then the control-plane node.
func (u *Units) StopKind(ctx context.Context, cluster string) error {
	if cluster == "" {
		return ErrNoCluster
	}

	list, err := u.nodes(ctx, cluster)
	if err != nil {
		return err
	}

	for _, n := range byRole(list, true) {
		if !n.running {
			continue
		}

		if _, err = u.run(ctx, []string{dockerCLI, "stop", n.name}); err != nil {
			return err
		}
	}

	return nil
}
