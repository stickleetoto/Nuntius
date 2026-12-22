package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"nuntius/internal/agent"
	"nuntius/internal/core/model"
)

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// serve starts hub serve and returns its two addresses.
func (d device) serve(t *testing.T) (report, enroll string) {
	t.Helper()
	// A second App shares the state directory, as a second process would.
	var output safeBuffer
	server := *d.App
	server.err = &output
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, []string{"hub", "serve", "--listen", "127.0.0.1:0", "--enroll-listen", "127.0.0.1:0", "--timeout", "1ns"})
	}()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	pattern := regexp.MustCompile(`reports +(\S+) \(this machine only\)\n +enrollment +(\S+)\n`)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if m := pattern.FindStringSubmatch(output.String()); m != nil {
			return m[1], m[2]
		}
	}
	t.Fatal("hub did not start: " + output.String())
	return "", ""
}

func TestHubAndAgentCommands(t *testing.T) {
	hubSide := newDevice(t, hostState("linux", "amd64", 1500, time.Now()))
	if err := hubSide.fail(t, "hub", "serve"); !strings.Contains(err.Error(), "hub init") {
		t.Fatal(err)
	}
	if err := hubSide.fail(t, "hub", "init", "--certificate-days", "6"); !strings.Contains(err.Error(), "between 7 and") {
		t.Fatal(err)
	}
	hubSide.run(t, "hub", "init")
	if err := hubSide.fail(t, "hub", "serve", "--listen", "0.0.0.0:0"); !strings.Contains(err.Error(), "--allow-remote") {
		t.Fatal(err)
	}
	_, enroll := hubSide.serve(t)
	code := strings.TrimSpace(hubSide.run(t, "hub", "code", "pi", "--group", "home"))

	pi := newDevice(t, hostState("linux", "arm64", 1500, time.Now()))
	if err := pi.fail(t, "agent", "run", "--once"); !errors.Is(err, agent.ErrNotEnrolled) {
		t.Fatal(err)
	}
	pi.in = strings.NewReader(code + "\n")
	pi.run(t, "agent", "enroll", enroll)
	if strings.Contains(pi.out.String()+pi.err.String(), code) {
		t.Fatal("code was printed")
	}
	// The command timeout must not cut off a long queue.
	pi.run(t, "agent", "run", "--once", "--timeout", "1ns")
	if text := pi.run(t, "agent", "status"); !strings.Contains(text, `"pi" at`) || !strings.Contains(text, "Waiting to be sent: 0") {
		t.Fatal(text)
	}

	var nodes []model.HubNodeStatus
	if err := json.Unmarshal([]byte(hubSide.run(t, "hub", "nodes", "--json")), &nodes); err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Alias != "pi" || nodes[0].Group != "home" || nodes[0].Connection != model.ConnectionFresh || nodes[0].Reports != 1 {
		t.Fatalf("%+v", nodes)
	}

	// A scheduler starts the agent every hour.
	pi.run(t, "agent", "run", "--once", "--interval", "1h")
	if err := json.Unmarshal([]byte(hubSide.run(t, "hub", "nodes", "--json")), &nodes); err != nil || nodes[0].IntervalSeconds != 3600 {
		t.Fatal(nodes, err)
	}

	hubSide.in = strings.NewReader("")
	hubSide.fail(t, "hub", "revoke", "pi")
	pi.run(t, "agent", "run", "--once")
	hubSide.run(t, "hub", "revoke", "pi", "--yes")
	if err := pi.fail(t, "agent", "run", "--once"); !errors.As(err, new(*agent.RefusedError)) {
		t.Fatal(err)
	}
	audit := hubSide.run(t, "hub", "audit")
	for _, want := range []string{"hub_init", "code_create", "enroll", "revoke", "refused"} {
		if !strings.Contains(audit, want) {
			t.Fatalf("%s is missing:\n%s", want, audit)
		}
	}
	if strings.Contains(audit, strings.Split(code, ".")[1]) {
		t.Fatal("audit shows the code")
	}
}

func TestUntimedCommands(t *testing.T) {
	for line, want := range map[string]bool{
		"mcp": true, "watch": true, "hub serve": true, "agent run": true, "agent run --once": true, "agent enroll hub": true,
		"agent status": false, "hub": false, "info": false,
	} {
		if got := untimed(strings.Fields(line)); got != want {
			t.Errorf("%s: %v", line, got)
		}
	}
}
