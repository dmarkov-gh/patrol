package web

import (
	"bytes"
	"strconv"
	"testing"
)

func TestEncodeMapOrderStable(t *testing.T) {
	t.Parallel()

	m := map[string]string{}
	for i := range 20 {
		m["k"+strconv.Itoa(i)] = "v"
	}

	first, err := encode(m)
	if err != nil {
		t.Fatal(err)
	}

	for range 20 {
		again, err := encode(m)
		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(first, again) {
			t.Fatalf("encodings differ:\n%s\n%s", first, again)
		}
	}
}
