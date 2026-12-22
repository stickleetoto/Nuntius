package update

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"nuntius/internal/osservice"
	"nuntius/pkg/version"
)

// realProgram builds Nuntius from this tree, with another version if it is not
// empty.
func realProgram(t *testing.T, newVersion string) []byte {
	t.Helper()
	dir := t.TempDir()
	args := []string{"build", "-buildvcs=false", "-ldflags=-s -w", "-o", filepath.Join(dir, "nuntius")}
	if newVersion != "" {
		source, err := filepath.Abs("../../pkg/version/version.go")
		if err != nil {
			t.Fatal(err)
		}
		changed := filepath.Join(dir, "version.go")
		writeFile(t, changed, []byte(fmt.Sprintf("package version\n\nconst Version = %q\n", newVersion)), 0o600)
		overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{source: changed}})
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(dir, "overlay.json"), overlay, 0o600)
		args = append(args, "-overlay", filepath.Join(dir, "overlay.json"))
	}
	command := exec.Command("go", append(args, "../../cmd/nuntius")...)
	command.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(dir, "nuntius"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

// TestUpdateWithRealAgentAndHub updates the real program while its hub and its
// agent run, and returns. Both must keep their settings and go on reporting.
func TestUpdateWithRealAgentAndHub(t *testing.T) {
	if testing.Short() {
		t.Skip("builds Nuntius twice")
	}
	ctx := context.Background()
	u := install(t, realProgram(t, ""))
	if err := os.RemoveAll(u.Home); err != nil {
		t.Fatal(err)
	}
	u.Version, u.HealthWait = version.Version, 2*time.Second
	agentHome, hubHome := filepath.Join(t.TempDir(), "agent"), filepath.Join(t.TempDir(), "hub")
	run := func(home, input string, args ...string) string {
		t.Helper()
		command := exec.Command(u.Executable, args...)
		command.Env = append(os.Environ(), "NUNTIUS_HOME="+home)
		command.Stdin = strings.NewReader(input)
		var stderr bytes.Buffer
		command.Stderr = &stderr
		out, err := command.Output()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, stderr.String())
		}
		return string(out)
	}
	reports, enroll := freeAddress(t), freeAddress(t)
	run(hubHome, "", "hub", "init")
	run(hubHome, "", "hub", "configure", "--listen", reports, "--enroll-listen", enroll)

	hub := &processes{executable: u.Executable, home: hubHome, role: osservice.Hub}
	agent := &processes{executable: u.Executable, home: agentHome, role: osservice.Agent}
	// The hub starts first, so the agent does not wait for its next attempt.
	for _, service := range []*processes{hub, agent} {
		t.Cleanup(func() { service.Stop(ctx, service.role) })
		u.Managers = append(u.Managers, service)
	}
	received := func() (count int) {
		reports, _ := filepath.Glob(filepath.Join(hubHome, "hub", "reports", "*", "*.json"))
		return len(reports)
	}
	waitFor := func(what string, done func() bool) {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); !done(); time.Sleep(50 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s did not happen", what)
			}
		}
	}

	if err := hub.Start(ctx, hub.role); err != nil {
		t.Fatal(err)
	}
	waitFor("the start of the hub", func() bool {
		connection, err := net.Dial("tcp", enroll)
		if err == nil {
			connection.Close()
		}
		return err == nil
	})
	code := run(hubHome, "", "hub", "code", "living-room")
	run(agentHome, code, "agent", "enroll", enroll, "--report-address", reports)
	run(agentHome, "", "agent", "configure", "--interval", "1h")
	if err := agent.Start(ctx, agent.role); err != nil {
		t.Fatal(err)
	}
	waitFor("the first report", func() bool { return received() == 1 })

	source := writeRelease(t, realProgram(t, "99.0.0"), releaseOptions{version: "99.0.0"})
	r, err := u.Apply(ctx, source, unsigned)
	if err != nil || len(r.Services) != 2 || len(r.Notes) != 0 {
		t.Fatalf("%v, %+v", err, r)
	}
	if v := installedVersion(t, u); v != "99.0.0" {
		t.Fatalf("installed %s", v)
	}
	waitFor("a report of the new version", func() bool { return received() == 2 })
	if _, _, err := u.Rollback(ctx, false); err != nil {
		t.Fatal(err)
	}
	waitFor("a report after the return", func() bool { return received() == 3 })
	if v := installedVersion(t, u); v != version.Version || !agent.running() || !hub.running() {
		t.Fatalf("installed %s, agent %v, hub %v", v, agent.running(), hub.running())
	}
	if nodes := run(hubHome, "", "hub", "nodes"); !strings.Contains(nodes, "living-room") {
		t.Fatalf("got %s", nodes)
	}
	t.Logf("%s/%s: %+v", runtime.GOOS, runtime.GOARCH, r.State)
}
