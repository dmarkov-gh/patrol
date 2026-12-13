// Command needsgen writes ui/src/api/needs.json, the features' needs for eslint, and ui/src/api/manifest.ts, the page's
// feature manifest; run it from app/.
package main

import (
	"fmt"
	"os"

	"patrol/internal/featurelist"
	"patrol/internal/web"
)

const outMode = os.FileMode(0o600)

func main() {
	for _, out := range []struct {
		path string
		src  func() ([]byte, error)
	}{
		{"../ui/src/api/needs.json", featurelist.NeedsJSON},
		{"../ui/src/api/manifest.ts", func() ([]byte, error) { return featurelist.ManifestTS(web.PhoneWindowCommands()) }},
	} {
		src, err := out.src()
		if err == nil {
			err = os.WriteFile(out.path, src, outMode)
		}

		if err != nil {
			fmt.Fprintf(os.Stderr, "needsgen: %v\n", err)
			os.Exit(1)
		}
	}
}
