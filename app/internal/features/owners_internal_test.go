package features

import "testing"

func TestOwnerIndexFirstByName(t *testing.T) {
	t.Parallel()

	shared := Feature{Jobs: []string{"j"}, Checks: []string{"c"}, Pages: []string{"p"}}
	o := indexOf(Set{"zeta": shared, "alpha": shared})

	for kind, m := range map[string]map[string]string{"jobs": o.jobs, "checks": o.checks, "pages": o.pages} {
		for _, owner := range m {
			if owner != "alpha" {
				t.Errorf("%s: owner %q, want alpha", kind, owner)
			}
		}

		if len(m) != 1 {
			t.Errorf("%s: %d entries, want 1", kind, len(m))
		}
	}
}
