// Command featuregen writes zz_features.go, the list of app/features/* declarations; go:generate runs it from
// app/internal/featurelist.
package main

import (
	"fmt"
	"os"

	"patrol/internal/featuregen"
)

const outMode = os.FileMode(0o600)

func main() {
	src, err := featuregen.Source("../../features", "patrol/features")
	if err == nil {
		err = os.WriteFile("zz_features.go", src, outMode)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "featuregen: %v\n", err)
		os.Exit(1)
	}
}
