package area_test

import (
	"testing"

	"patrol/internal/area"
	"patrol/internal/features"
)

func TestTargetRunKinds(t *testing.T) {
	t.Parallel()

	if features.RunDeep != area.KindDeep || features.RunMessage != area.KindMessage {
		t.Errorf("a target's runs %q and %q are not the stored kinds %q and %q",
			features.RunDeep, features.RunMessage, area.KindDeep, area.KindMessage)
	}
}
