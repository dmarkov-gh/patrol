package cmux

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"sync/atomic"
	"testing"
	"time"
)

// A closed workspace fails one call, after which a new server takes over behind the client's back; a probe's failure
// does not replace the server.
func TestProxyMCPFollowsNewWorkspace(t *testing.T) {
	t.Parallel()

	clientIn, client := io.Pipe()
	replies, clientOut := io.Pipe()
	server, serverIn := io.Pipe()
	serverOut, answers := io.Pipe()
	nextServer, nextIn := io.Pipe()
	nextOut, nextAnswers := io.Pipe()

	var elapsed, restarts atomic.Int64

	start := time.Now()
	p := &mcpProxy{clientIn: clientIn, clientOut: clientOut, serverIn: serverIn, serverOut: serverOut,
		workspace: "ws-a",
		restart: func(context.Context) (string, *mcpServer, error) {
			restarts.Add(1)

			return "ws-b", &mcpServer{in: nextIn, out: nextOut}, nil
		},
		now:  func() time.Time { return start.Add(time.Duration(elapsed.Load())) },
		idle: mcpIdle, bound: time.Minute}

	done := make(chan error, 1)

	go func() {
		_, err := p.relay(t.Context())
		done <- err
	}()

	got, next, seen := bufio.NewReader(server), bufio.NewReader(nextServer), bufio.NewReader(replies)
	line := func(r *bufio.Reader) string {
		t.Helper()

		s, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}

		return s
	}
	put := func(w io.Writer, s string) {
		t.Helper()

		if _, err := io.WriteString(w, s); err != nil {
			t.Fatal(err)
		}
	}
	passes := func(from io.Writer, to *bufio.Reader, sent string) {
		t.Helper()

		put(from, sent)

		if s := line(to); s != sent {
			t.Fatalf("got %q, want %q", s, sent)
		}
	}

	wants := func(r *bufio.Reader, want string) {
		t.Helper()

		if s := line(r); s != want {
			t.Fatalf("got %q, want %q", s, want)
		}
	}
	ends := func(r *bufio.Reader) {
		t.Helper()

		if rest, err := r.ReadString('\n'); err != io.EOF || rest != "" {
			t.Fatalf("input of a server done with: %q, %v", rest, err)
		}
	}

	hello := `{"id":0,"method":"initialize"}` + "\n"
	ready := `{"method":"notifications/initialized"}` + "\n"
	lost := `,"result":{"isError":true,"content":[{"type":"text","text":"not_found: Workspace not found: ws-a"}]}}` + "\n"

	passes(client, got, hello)
	passes(answers, seen, `{"id":0,"result":{}}`+"\n")
	passes(client, got, ready)

	elapsed.Add(int64(time.Minute))

	call := `{"id":1,"method":"tools/call"}` + "\n"
	put(client, call)

	for range mcpProbes {
		var probe mcpMessage
		if err := json.Unmarshal([]byte(line(got)), &probe); err != nil {
			t.Fatal(err)
		}

		put(answers, `{"id":`+string(probe.ID)+lost)
	}

	if s := line(got); s != call || restarts.Load() != 0 {
		t.Fatalf("after failed probes: server got %q, restarts %d", s, restarts.Load())
	}

	second := `{"id":3,"method":"tools/call"}` + "\n"
	passes(client, got, second)
	passes(answers, seen, `{"id":1`+lost)

	if n := restarts.Load(); n != 0 {
		t.Fatalf("restarts %d with a call pending", n)
	}

	put(answers, `{"id":3`+lost)

	wants(next, hello)
	put(nextAnswers, `{"id":0,"result":{}}`+"\n")
	wants(next, ready)

	var reset struct {
		ID     string `json:"id"`
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	if err := json.Unmarshal([]byte(line(next)), &reset); err != nil {
		t.Fatal(err)
	}

	if reset.Params.Name != "reset" {
		t.Fatalf("new server got %+v, want a reset", reset)
	}

	put(nextAnswers, `{"id":"`+reset.ID+`","result":{}}`+"\n")

	wants(seen, `{"id":3`+lost)
	ends(got)

	passes(client, next, `{"id":2,"method":"tools/call"}`+"\n")
	passes(nextAnswers, seen, `{"id":2,"result":{}}`+"\n")

	if err := client.Close(); err != nil {
		t.Fatal(err)
	}

	ends(next)

	if err := nextAnswers.Close(); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}

	if n := restarts.Load(); n != 1 {
		t.Fatalf("restarts %d", n)
	}
}

// A tools/call after the idle gap goes behind a probe whose reply the client never sees; no other call does.
func TestProxyMCPWakesAfterIdle(t *testing.T) {
	t.Parallel()

	clientIn, client := io.Pipe()
	replies, clientOut := io.Pipe()
	server, serverIn := io.Pipe()
	serverOut, answers := io.Pipe()

	var elapsed atomic.Int64

	start := time.Now()
	p := &mcpProxy{clientIn: clientIn, clientOut: clientOut, serverIn: serverIn, serverOut: serverOut,
		now:  func() time.Time { return start.Add(time.Duration(elapsed.Load())) },
		idle: mcpIdle, bound: time.Minute}

	done := make(chan error, 1)

	go func() {
		_, err := p.relay(t.Context())
		done <- err
	}()

	got, seen := bufio.NewReader(server), bufio.NewReader(replies)
	line := func(r *bufio.Reader) string {
		t.Helper()

		s, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}

		return s
	}
	put := func(w io.Writer, s string) {
		t.Helper()

		if _, err := io.WriteString(w, s); err != nil {
			t.Fatal(err)
		}
	}
	forwarded := func(sent string) {
		t.Helper()

		put(client, sent)

		if s := line(got); s != sent {
			t.Fatalf("server got %q, want %q", s, sent)
		}
	}
	answered := func(sent string) {
		t.Helper()

		put(answers, sent)

		if s := line(seen); s != sent {
			t.Fatalf("client got %q, want %q", s, sent)
		}
	}

	forwarded(`{"id":1,"method":"tools/call"}` + "\n")
	elapsed.Add(int64(time.Minute))
	forwarded(`{"id":2,"method":"tools/call"}` + "\n") // one is pending
	answered(`{"id":1,"result":{}}` + "\n")
	answered(`{"id":2,"result":{}}` + "\n")
	forwarded(`{"id":3,"method":"tools/call"}` + "\n") // no gap
	answered(`{"id":3,"result":{}}` + "\n")

	elapsed.Add(int64(time.Minute))
	forwarded(`{"id":4,"method":"tools/list"}` + "\n")
	answered(`{"id":4,"result":{}}` + "\n")

	call := `{"id":5,"method":"tools/call","params":{"name":"eval"}}` + "\n"
	put(client, call)

	probed := func(reply string) {
		t.Helper()

		var probe struct {
			ID     string `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name      string            `json:"name"`
				Arguments map[string]string `json:"arguments"`
			} `json:"params"`
		}
		if err := json.Unmarshal([]byte(line(got)), &probe); err != nil {
			t.Fatal(err)
		}

		if probe.Method != mcpToolsCall || probe.Params.Name != "eval" || probe.Params.Arguments["code"] != "0" {
			t.Fatalf("probe %+v", probe)
		}

		put(answers, `{"id":"`+probe.ID+`",`+reply+"}\n")
	}
	probed(`"error":{"code":-1,"message":"Socket closed before reply"}`)
	probed(`"result":{"isError":true}`)
	probed(`"result":{}`)

	if s := line(got); s != call {
		t.Fatalf("after the probes the server got %q", s)
	}

	answered(`{"id":5,"result":{}}` + "\n")

	if err := client.Close(); err != nil {
		t.Fatal(err)
	}

	if rest, err := got.ReadString('\n'); err != io.EOF || rest != "" {
		t.Fatalf("server input after the client left: %q, %v", rest, err)
	}

	if err := answers.Close(); err != nil {
		t.Fatal(err)
	}

	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
