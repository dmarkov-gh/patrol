package featurelist_test

import (
	"bytes"
	"os"
	"testing"

	"patrol/internal/featuregen"
)

func TestZzFeaturesFresh(t *testing.T) {
	t.Parallel()

	want, err := featuregen.Source("../../features", "patrol/features")
	if err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile("zz_features.go")
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, want) {
		t.Fatal("zz_features.go is stale: run `go generate ./internal/featurelist` from app/")
	}
}
