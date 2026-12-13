package gate

import (
	"testing"
	"time"
)

func TestMakeWaitsFollowTheSection(t *testing.T) {
	t.Parallel()

	var zero Config
	if zero.Silence() != DefaultMakeSilence || zero.LongWait() != DefaultMakeLongWait || zero.StopTimeout() != DefaultMakeStopTimeout {
		t.Errorf("a config that sets none waits %s, %s, %s", zero.Silence(), zero.LongWait(), zero.StopTimeout())
	}

	var c Config

	c.MakeSilence, c.MakeLongWait, c.MakeStopTimeout = time.Minute, 2*time.Minute, 3*time.Second

	if c.Silence() != time.Minute || c.LongWait() != 2*time.Minute || c.StopTimeout() != 3*time.Second {
		t.Errorf("a set config waits %s, %s, %s", c.Silence(), c.LongWait(), c.StopTimeout())
	}

	d := DefaultMake()
	if d.MakeSilence != DefaultMakeSilence || d.MakeLongWait != DefaultMakeLongWait || d.MakeStopTimeout != DefaultMakeStopTimeout {
		t.Errorf("DefaultMake = %+v", d)
	}
}
