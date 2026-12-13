package release

import (
	"encoding/json"
	"fmt"
)

// workload is the live ReplicaSets of one controller; Settled while a single one runs its spec ready.
type workload struct {
	Settled bool
	Live    []podTemplate
}

type podTemplate struct {
	Labels     map[string]string
	Containers []container
}

type container struct {
	Name  string `json:"name"`
	Image string `json:"image"`
}

// workloads groups a ReplicaSet list by controller, dropping those that are scaled to zero.
func workloads(out []byte) ([]workload, error) {
	//nolint:tagliatelle // kubectl wire format
	var list struct {
		Items []struct {
			Metadata struct {
				Name       string `json:"name"`
				Generation int64  `json:"generation"`
				Owners     []struct {
					Kind       string `json:"kind"`
					Name       string `json:"name"`
					Controller bool   `json:"controller"`
				} `json:"ownerReferences"`
			} `json:"metadata"`
			Spec struct {
				Replicas int `json:"replicas"`
				Template struct {
					Metadata struct {
						Labels map[string]string `json:"labels"`
					} `json:"metadata"`
					Spec struct {
						Containers []container `json:"containers"`
					} `json:"spec"`
				} `json:"template"`
			} `json:"spec"`
			Status struct {
				ObservedGeneration int64 `json:"observedGeneration"`
				Replicas           int   `json:"replicas"`
				ReadyReplicas      int   `json:"readyReplicas"`
			} `json:"status"`
		} `json:"items"`
	}

	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("decode replicasets: %w", err)
	}

	var found []workload

	index := map[string]int{}

	for _, rs := range list.Items {
		spec, s := rs.Spec, rs.Status
		if spec.Replicas <= 0 && s.Replicas <= 0 {
			continue
		}

		key := "ReplicaSet/" + rs.Metadata.Name

		for _, o := range rs.Metadata.Owners {
			if o.Controller {
				key = o.Kind + "/" + o.Name
			}
		}

		i, ok := index[key]
		if !ok {
			i = len(found)
			index[key] = i

			found = append(found, workload{})
		}

		w := &found[i]
		w.Settled = !ok && s.ObservedGeneration >= rs.Metadata.Generation &&
			s.Replicas == spec.Replicas && s.ReadyReplicas == spec.Replicas
		w.Live = append(w.Live, podTemplate{Labels: spec.Template.Metadata.Labels, Containers: spec.Template.Spec.Containers})
	}

	return found, nil
}
