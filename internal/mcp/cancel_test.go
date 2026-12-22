package mcp

import (
	"bufio"
	"context"
	"io"
	"net/netip"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
)

type blockingProbe struct {
	*recordingProbe
	started chan struct{}
}

func (p blockingProbe) Ping(ctx context.Context, _ netip.Addr, _ int, _ time.Duration) (model.PingResult, error) {
	p.started <- struct{}{}
	<-ctx.Done()
	return model.PingResult{}, ctx.Err()
}

const pingCall = `{"jsonrpc":"2.0","id":%ID%,"method":"tools/call","params":{"name":"nuntius_ping","arguments":{"target":"127.0.0.1"}}}` + "\n"

func pingRequest(id string) string { return strings.Replace(pingCall, "%ID%", id, 1) }

// A cancelled request ends its measurement and gets no answer. Waiting requests
// can be cancelled too, and the others keep their order.
func TestCancelStopsMeasurement(t *testing.T) {
	in, client := io.Pipe()
	answers, out := io.Pipe()
	started := make(chan struct{}, 3)
	server := New(Dependencies{Path: service.PathService{Probe: blockingProbe{&recordingProbe{}, started}}, Timeout: 20 * time.Second})
	done := make(chan error, 1)
	go func() {
		done <- server.Serve(context.Background(), in, out)
		out.Close()
	}()
	begin := time.Now()
	go func() {
		io.WriteString(client, pingRequest(`"a"`)+pingRequest(`2`))
		<-started
		for _, id := range []string{`{"x":1}`, `"unknown"`, `2`, `"a"`} {
			io.WriteString(client, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":`+id+`}}`+"\n")
		}
		io.WriteString(client, `{"jsonrpc":"2.0","id":3,"method":"ping"}`+"\n")
		client.Close()
	}()
	var lines []string
	for scanner := bufio.NewScanner(answers); scanner.Scan(); {
		lines = append(lines, scanner.Text())
	}
	if err := <-done; err != nil || len(lines) != 1 || !strings.Contains(lines[0], `"id":3`) {
		t.Fatalf("%v %q", err, lines)
	}
	if len(started) != 0 || time.Since(begin) > 10*time.Second {
		t.Fatalf("%d further measurements, %s", len(started), time.Since(begin))
	}
}

// Scripts pipe their requests and close the input before the answers exist.
func TestEndOfInputStillAnswers(t *testing.T) {
	var out strings.Builder
	server := New(Dependencies{Path: service.PathService{Probe: blockingProbe{&recordingProbe{}, make(chan struct{}, 1)}}, Timeout: 50 * time.Millisecond})
	if err := server.Serve(context.Background(), strings.NewReader(pingRequest("1")), &out); err != nil || !strings.Contains(out.String(), `"id":1`) {
		t.Fatalf("%v %q", err, out.String())
	}
}

func TestServeEndsWithItsContext(t *testing.T) {
	in, client := io.Pipe()
	defer client.Close()
	ctx, cancel := context.WithCancel(context.Background())
	started, done := make(chan struct{}, 1), make(chan error, 1)
	server := New(Dependencies{Path: service.PathService{Probe: blockingProbe{&recordingProbe{}, started}}, Timeout: 20 * time.Second})
	go func() { done <- server.Serve(ctx, in, io.Discard) }()
	io.WriteString(client, pingRequest("1"))
	<-started
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not stop")
	}
}

// A script may close its input and wait, but many slow requests must not keep a
// server alive for long after its client is gone.
func TestWorkAfterEndOfInputIsBounded(t *testing.T) {
	serve := func(requests int, afterInput time.Duration) (string, time.Duration, error) {
		server := New(Dependencies{Path: service.PathService{Probe: blockingProbe{&recordingProbe{}, make(chan struct{}, 20)}}, Timeout: 100 * time.Millisecond})
		server.afterInput = afterInput
		var out strings.Builder
		started := time.Now()
		err := server.Serve(context.Background(), strings.NewReader(strings.Repeat(pingRequest("1"), requests)), &out)
		return out.String(), time.Since(started), err
	}
	if out, _, err := serve(2, time.Minute); err != nil || strings.Count(out, "\n") != 2 {
		t.Errorf("%v %s", err, out)
	}
	if _, took, err := serve(30, 300*time.Millisecond); err == nil || took > 2*time.Second {
		t.Errorf("%v after %s", err, took)
	}
}

// Only strings and numbers can be IDs. Anything else must not stop the server.
func TestInvalidRequestIDIsRefused(t *testing.T) {
	var in, out strings.Builder
	for _, id := range []string{"{}", "[1]", "true", `{"a":[1]}`} {
		in.WriteString(`{"jsonrpc":"2.0","id":` + id + `,"method":"ping"}` + "\n")
	}
	in.WriteString(`{"jsonrpc":"2.0","id":"ok","method":"ping"}` + "\n")
	if err := New(Dependencies{}).Serve(context.Background(), strings.NewReader(in.String()), &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.Count(got, `"code":-32600`) != 4 || strings.Count(got, "\n") != 5 || !strings.Contains(got, `"id":"ok"`) {
		t.Error(got)
	}
}
