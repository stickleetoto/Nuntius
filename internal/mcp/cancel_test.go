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
