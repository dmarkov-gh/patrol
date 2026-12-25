package docker

type (
	// PowerView is a row for each feature with power, whose state the features hold.
	PowerView struct {
		Units []PowerUnit `json:"units"`
	}

	// PowerUnit is a feature with power: its switch, a move under way, who needs it, when its idle time ends.
	PowerUnit struct {
		Name       string   `json:"name"`
		On         bool     `json:"on"`
		By         string   `json:"by,omitempty"`
		At         int64    `json:"at,omitempty"`
		Cluster    string   `json:"cluster,omitempty"`
		Moving     string   `json:"moving,omitempty"` // starting|stopping
		Managed    bool     `json:"managed"`
		Switch     bool     `json:"switch,omitempty"` // an on/off switch with nothing to start or stop
		Needs      []string `json:"needs,omitempty"`
		StopAt     int64    `json:"stop_at,omitempty"`
		Idle       int64    `json:"idle,omitempty"` // seconds
		Containers int      `json:"containers,omitempty"`
		NodesUp    int      `json:"nodes_up,omitempty"`
		Nodes      int      `json:"nodes,omitempty"`
		MovedAt    int64    `json:"moved_at,omitempty"`
		Verb       string   `json:"verb,omitempty"`
		RetryAt    int64    `json:"retry_at,omitempty"`
		Error      string   `json:"error,omitempty"`
	}

	// DockerUsageView is the last usage read; with docker down (Up false) every figure is empty. CPU is percent of one core.
	DockerUsageView struct { //nolint:revive // the page's type name
		Up         bool           `json:"up"`
		At         int64          `json:"at,omitempty"`
		Running    int            `json:"running"`
		Stopped    int            `json:"stopped"`
		Foreign    []ContainerRow `json:"foreign,omitempty"`
		Own        []ContainerRow `json:"own,omitempty"`
		CPU        float64        `json:"cpu"`
		Mem        int64          `json:"mem"`
		MemLimit   int64          `json:"mem_limit"`
		KindCPU    float64        `json:"kind_cpu"`
		KindMem    int64          `json:"kind_mem"`
		KindNodes  int            `json:"kind_nodes"`
		Error      string         `json:"error,omitempty"`
		UseError   string         `json:"use_error,omitempty"`
		Namespaces NamespacesView `json:"namespaces"`
	}

	// ContainerRow is a running container: in Foreign one patrol did not start, Cluster naming the kind cluster of a node;
	// in Own one of a `patrol make` run, which Run names.
	ContainerRow struct {
		Name    string `json:"name"`
		Image   string `json:"image"`
		Cluster string `json:"cluster,omitempty"`
		Run     string `json:"run,omitempty"`
		Since   int64  `json:"since,omitempty"`
	}

	// NamespacesView is the namespaces outside the system ones; State is up, down or unmanaged, and only up has rows.
	NamespacesView struct {
		State string         `json:"state"`
		Rows  []NamespaceRow `json:"rows,omitempty"`
		Error string         `json:"error,omitempty"`
	}

	NamespaceRow struct {
		Name     string `json:"name"`
		Pods     int    `json:"pods"`
		NotReady int    `json:"not_ready"`
	}

	// DockerDiskView is the last `docker system df` read; with docker down (Up false) it has no rows.
	DockerDiskView struct { //nolint:revive // the page's type name
		Up    bool      `json:"up"`
		At    int64     `json:"at,omitempty"`
		Rows  []DiskRow `json:"rows,omitempty"`
		Error string    `json:"error,omitempty"`
	}

	// DiskRow is one type of `docker system df`, in bytes; Percent is unset where docker prints none.
	DiskRow struct {
		Type        string `json:"type"`
		Size        int64  `json:"size"`
		Reclaimable int64  `json:"reclaimable"`
		Percent     *int   `json:"percent,omitempty"`
		Active      int    `json:"active"`
		Total       int    `json:"total"`
	}
)
