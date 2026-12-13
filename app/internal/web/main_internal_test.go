package web

import "testing/fstest"

// testPage is a built page with the one entry script bundleName looks for.
func testPage() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte(`<html><head><script type="module" src="/patrol/assets/index-stub.js"></script></head><body><div id="root"></div></body></html>`)},
		"assets/index-stub.js": {Data: []byte("")},
	}
}
