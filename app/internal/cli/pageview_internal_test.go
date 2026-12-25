package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"patrol/internal/sock"
)

func TestAskSocket(t *testing.T) {
	t.Parallel()

	dir, err := os.MkdirTemp("", "as") //nolint:usetesting // t.TempDir can pass the socket path cap
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	path := filepath.Join(dir, "s")

	var reply string

	if err = askSocket(t.Context(), path, "p", "ping", &reply); !errors.Is(err, ErrNotRunning) {
		t.Errorf("no listener: %v", err)
	}

	l, err := sock.Listen(t.Context(), path)
	if err != nil {
		t.Skipf("no unix socket in this sandbox: %v", err)
	}

	done := make(chan struct{})

	go func() {
		defer close(done)

		// The first connection is answered, the second closed after its request.
		for _, answer := range []bool{true, false} {
			conn, aerr := l.Accept()
			if aerr != nil {
				return
			}

			var req string
			if json.NewDecoder(conn).Decode(&req) == nil && answer {
				if werr := json.NewEncoder(conn).Encode(req + " pong"); werr != nil {
					t.Error(werr)
				}
			}

			_ = conn.Close()
		}
	}()

	t.Cleanup(func() {
		_ = l.Close()

		<-done
	})

	if err = askSocket(t.Context(), path, "p", "ping", &reply); err != nil || reply != "ping pong" {
		t.Errorf("round trip: %q, %v", reply, err)
	}

	err = askSocket(t.Context(), path, "agent act", "ping", &reply)
	if !errors.Is(err, io.EOF) || !strings.HasPrefix(err.Error(), "agent act: ") {
		t.Errorf("closed connection: %v", err)
	}
}
