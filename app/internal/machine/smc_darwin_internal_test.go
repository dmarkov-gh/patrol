//go:build darwin && cgo

package machine

import (
	"errors"
	"testing"
)

func TestReadCPUTemps(t *testing.T) {
	t.Parallel()

	temps, err := readCPUTemps(t.Context())
	if errors.Is(err, errOpen) {
		t.Skip(err)
	}

	if err != nil {
		t.Fatal(err)
	}

	if top, herr := hottest(temps); herr != nil {
		t.Errorf("hottest of %v = %v, %v", temps, top, herr)
	}
}
