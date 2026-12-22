package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
	"nuntius/internal/core/service"
)

type fixedState struct{ state model.NetworkState }

func (f fixedState) Collect(context.Context) (model.NetworkState, error) { return f.state, nil }

type fixedLinks map[string]model.LinkKind

func (f fixedLinks) Kinds(context.Context, []model.NetworkInterface) map[string]model.LinkKind {
	return f
}
func (fixedLinks) Egress(context.Context, []model.NetworkInterface) (string, string) { return "", "" }

// device is one simulated installation with its own state directory.
type device struct {
	*App
	out, err *bytes.Buffer
}

func newDevice(t *testing.T, state model.NetworkState) device {
	t.Helper()
	t.Setenv("NUNTIUS_HOME", t.TempDir())
	d := device{out: &bytes.Buffer{}, err: &bytes.Buffer{}}
	app, err := New(d.out, d.err)
	if err != nil {
		t.Fatal(err)
	}
	d.App = app
	d.in = strings.NewReader("")
	d.observations.Collector = fixedState{state}
	d.observations.Inspector = fixedLinks{"eth0": model.LinkEthernet}
	return d
}

func (d device) run(t *testing.T, args ...string) string {
	t.Helper()
	d.out.Reset()
	d.err.Reset()
	if err := d.Run(context.Background(), args); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, d.err)
	}
	return d.out.String()
}

func (d device) fail(t *testing.T, args ...string) error {
	t.Helper()
	d.out.Reset()
	d.err.Reset()
	err := d.Run(context.Background(), args)
	if err == nil {
		t.Fatalf("%v succeeded: %s", args, d.out)
	}
	return err
}

func hostState(os, arch string, mtu int, at time.Time, warnings ...string) model.NetworkState {
	return model.NetworkState{
		CapturedAt: at, Hostname: "same-host", OS: os, Arch: arch,
		Interfaces: []model.NetworkInterface{{Name: "eth0", MTU: mtu, Flags: []string{"up"}, Addresses: []model.IPAddress{{CIDR: "192.0.2.10/24"}}}},
		Routes:     []model.Route{{Destination: "0.0.0.0/0", Gateway: "192.0.2.1", Interface: "eth0"}},
		DNS:        model.DNSConfig{Servers: []string{"192.0.2.53"}},
		Warnings:   warnings,
	}
}

// The v0.6 roadmap scenario: files from two devices with the same host name are
// imported from one directory and compared offline.
func TestOfflineComparisonOfTwoDevices(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	shared := t.TempDir()
	windows := newDevice(t, hostState("windows", "amd64", 1500, now))
	pi := newDevice(t, hostState("linux", "arm64", 1280, now.Add(-2*time.Minute), "dns: failed"))
	for name, d := range map[string]device{"windows": windows, "pi": pi} {
		d.run(t, "node", "add", "me")
		d.run(t, "node", "export", "--out", filepath.Join(shared, name+".json"))
	}

	reader := newDevice(t, model.NetworkState{})
	first := reader.run(t, "node", "import", shared)
	if strings.Count(first, "New device registered") != 2 {
		t.Fatal(first)
	}
	if again := reader.run(t, "node", "import", shared); strings.Count(again, "already stored") != 2 {
		t.Fatal(again)
	}
	var nodes []model.NodeSummary
	if err := json.Unmarshal([]byte(reader.run(t, "node", "list", "--json")), &nodes); err != nil || len(nodes) != 2 {
		t.Fatal(nodes, err)
	}
	for _, node := range nodes {
		if node.Observations != 1 || node.Local {
			t.Fatalf("%#v", node)
		}
		reader.run(t, "node", "rename", node.ID, node.OS)
	}

	var c model.NodeComparison
	if err := json.Unmarshal([]byte(reader.run(t, "node", "compare", "windows", "linux", "--save", "--json")), &c); err != nil {
		t.Fatal(err)
	}
	status := map[string]model.ComparisonStatus{}
	for _, item := range c.Items {
		status[item.Field] = item.Status
	}
	if status["ipv4.mtu"] != model.ComparisonDifferent || status["ipv4.link_kind"] != model.ComparisonSame || status["dns.status"] != model.ComparisonUnknown {
		t.Fatal(status)
	}
	if len(c.B.Missing) != 1 || c.B.Missing[0].Field != "dns" || c.SkewSeconds != 120 {
		t.Fatalf("%#v", c.B)
	}
	if out := reader.run(t, "node", "compare", "windows", "linux", "--max-skew", "1m"); !strings.Contains(out, "Warning: Observations are 2m0s apart") {
		t.Fatal(out)
	}
	if out := reader.run(t, "node", "comparisons"); strings.Count(out, "ipv4.mtu") != 1 {
		t.Fatal(out)
	}
}

func TestDamagedFilesAreNamedAndSkipped(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	d := newDevice(t, hostState("linux", "arm64", 1500, now))
	d.run(t, "node", "add", "pi")
	d.run(t, "node", "add", "desk", "--id", service.NewID("node"))
	desk, err := d.nodes.Resolve(context.Background(), "desk")
	if err != nil {
		t.Fatal(err)
	}
	damage := func(pattern string) string {
		files, _ := filepath.Glob(filepath.Join(d.root, "node", pattern))
		if len(files) == 0 {
			t.Fatal(pattern)
		}
		newest := files[len(files)-1]
		if err := os.WriteFile(newest, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		return newest
	}
	for i := range 2 {
		o := service.BuildObservation(desk.ID, hostState("linux", "arm64", 1400, now.Add(time.Duration(i)*time.Minute)), service.LinkFacts{}, model.DetailBasic)
		if _, err := d.imports.Import(context.Background(), o, ""); err != nil {
			t.Fatal(err)
		}
	}
	d.run(t, "node", "observe")
	d.run(t, "node", "compare", "pi", "desk", "--save")

	bad := damage("observations/" + desk.ID + "/*.json")
	if out := d.run(t, "node", "compare", "pi", "desk", "--save"); !strings.Contains(out, "Damaged observations skipped: 1") || !strings.Contains(d.err.String(), bad) {
		t.Fatal(out, d.err)
	}
	bad = damage("comparisons/*.json")
	if out := d.run(t, "node", "comparisons"); strings.Count(out, "ipv4.mtu") != 1 || !strings.Contains(d.err.String(), bad) {
		t.Fatal(out, d.err)
	}
	// Without any readable observation the command fails but still names the files.
	bad = damage("observations/" + desk.ID + "/*.json")
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(bad), "*.json"))
	if err := os.WriteFile(files[0], nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d.fail(t, "node", "compare", "pi", "desk")
	if !strings.Contains(d.err.String(), files[0]) || !strings.Contains(d.err.String(), files[1]) {
		t.Fatal(d.err)
	}
}

func TestDetailedExportNeedsConsent(t *testing.T) {
	d := newDevice(t, hostState("linux", "arm64", 1500, time.Now()))
	d.run(t, "node", "add", "pi")
	path := filepath.Join(t.TempDir(), "detail.json")
	for _, answer := range []string{"", "\n", "no\n", "y\n", "yes please\n"} {
		d.in = strings.NewReader(answer)
		if err := d.fail(t, "node", "export", "--detail", "--out", path); !errors.Is(err, errDeclined) {
			t.Fatal(err)
		}
		if prompt := d.err.String(); !strings.Contains(prompt, path) || !strings.Contains(prompt, "IP addresses") {
			t.Fatal(prompt)
		}
		if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 0 {
			t.Fatalf("answer %q left %v", answer, entries)
		}
	}
	d.in = strings.NewReader("yes\n")
	d.run(t, "node", "export", "--detail", "--out", path)
	if data, _ := os.ReadFile(path); !bytes.Contains(data, []byte("same-host")) {
		t.Fatalf("%s", data)
	}
	// Scripts skip the question, not the list of added fields.
	d.run(t, "node", "export", "--detail", "--yes", "--force", "--out", path)
	if notice := d.err.String(); !strings.Contains(notice, path) || !strings.Contains(notice, "IP addresses") || strings.Contains(notice, "Type yes") {
		t.Fatal(notice)
	}
}

func TestConsentPromptStopsWithContext(t *testing.T) {
	d := newDevice(t, hostState("linux", "arm64", 1500, time.Now()))
	d.run(t, "node", "add", "pi")
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	d.in = reader
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	path := filepath.Join(t.TempDir(), "detail.json")
	if err := d.Run(ctx, []string{"node", "export", "--detail", "--out", path}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("timed out prompt wrote a file")
	}
}

func TestExportKeepsExistingFile(t *testing.T) {
	d := newDevice(t, hostState("linux", "arm64", 1500, time.Now()))
	d.run(t, "node", "add", "pi")
	path := filepath.Join(t.TempDir(), "out.json")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	d.fail(t, "node", "export", "--out", path)
	if data, _ := os.ReadFile(path); string(data) != "keep" {
		t.Fatalf("%s", data)
	}
	d.run(t, "node", "export", "--out", path, "--force")
	if data, _ := os.ReadFile(path); !bytes.Contains(data, []byte(model.ObservationFormat)) || bytes.Contains(data, []byte("192.0.2")) {
		t.Fatalf("%s", data)
	}
	// Without --out the file goes to the Nuntius directory.
	d.run(t, "node", "export")
	if entries, err := os.ReadDir(filepath.Join(d.root, "exports")); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}

func TestImportReportsEachBadFile(t *testing.T) {
	d := newDevice(t, hostState("linux", "arm64", 1500, time.Now()))
	d.run(t, "node", "add", "pi")
	dir := t.TempDir()
	d.run(t, "node", "export", "--out", filepath.Join(dir, "a.json"))
	if err := os.WriteFile(filepath.Join(dir, "b.json"), []byte(`{"format":"nuntius.observation","schema_version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.fail(t, "node", "import", dir); !strings.Contains(err.Error(), "1 of 2") {
		t.Fatal(err)
	}
	if !strings.Contains(d.out.String(), "imported") || !strings.Contains(d.err.String(), "/node_id: required field is missing") {
		t.Fatal(d.out, d.err)
	}
	d.fail(t, "node", "import", dir, "--name", "two")
	d.fail(t, "node", "import", filepath.Join(dir, "missing.json"))
	d.fail(t, "node", "import", t.TempDir())
}

// cancelAfterSave ends the command once the first file is stored.
type cancelAfterSave struct {
	port.ObservationStorage
	cancel context.CancelFunc
}

func (c cancelAfterSave) SaveObservation(ctx context.Context, o model.Observation) (bool, int, error) {
	defer c.cancel()
	return c.ObservationStorage.SaveObservation(ctx, o)
}

func TestInterruptedImportReportsWhatWasDone(t *testing.T) {
	d := newDevice(t, hostState("linux", "arm64", 1500, time.Now()))
	d.run(t, "node", "add", "pi")
	dir := t.TempDir()
	for _, name := range []string{"a.json", "b.json", "c.json"} {
		d.run(t, "node", "export", "--out", filepath.Join(dir, name))
	}
	store := d.imports.Observations
	for _, args := range [][]string{{"node", "import", dir}, {"node", "import", dir, "--json"}} {
		ctx, cancel := context.WithCancel(context.Background())
		d.imports.Observations = cancelAfterSave{store, cancel}
		d.out.Reset()
		d.err.Reset()
		err := d.Run(ctx, args)
		if !errors.Is(err, context.Canceled) || !strings.Contains(d.err.String(), "2 of 3 files") || !strings.Contains(d.out.String(), "pi") {
			t.Fatal(err, d.out, d.err)
		}
	}
}

// fullStore behaves as if every save removed two old entries.
type fullStore struct{ port.ObservationStorage }

func (f fullStore) SaveObservation(ctx context.Context, o model.Observation) (bool, int, error) {
	added, _, err := f.ObservationStorage.SaveObservation(ctx, o)
	return added, 2, err
}

func TestRetentionIsReported(t *testing.T) {
	d := newDevice(t, hostState("linux", "arm64", 1500, time.Now()))
	d.run(t, "node", "add", "pi")
	d.imports.Observations = fullStore{d.imports.Observations}
	dir := t.TempDir()
	for _, name := range []string{"a.json", "b.json"} {
		d.run(t, "node", "export", "--out", filepath.Join(dir, name))
	}
	if out := d.run(t, "node", "import", dir); !strings.Contains(out, "Old observations removed: 4.") {
		t.Fatal(out)
	}
	if out := d.run(t, "node", "observe"); !strings.Contains(out, "Old observations removed: 2.") {
		t.Fatal(out)
	}
}

func TestForgetDeletesOnlyWhatWasConfirmed(t *testing.T) {
	d := newDevice(t, hostState("linux", "arm64", 1500, time.Now()))
	ctx := context.Background()
	d.run(t, "node", "add", "desk")
	d.run(t, "node", "observe")
	remote := service.NewID("node")
	var ids []string
	for i := range 3 {
		o := service.BuildObservation(remote, hostState("linux", "arm64", 1500, time.Now().Add(time.Duration(i)*time.Second)), service.LinkFacts{}, model.DetailBasic)
		if _, err := d.imports.Import(ctx, o, "pi"); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, o.ID)
	}
	dir := filepath.Join(d.root, "node", "observations", remote)
	leftover := filepath.Join(dir, ".nuntius-0123456789abcdef-1.tmp")
	if err := os.WriteFile(leftover, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	stored := func(id string) int {
		keys, err := d.nodes.Observations.ObservationIndex(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return len(keys)
	}

	if err := d.fail(t, "node", "forget", "pi"); !errors.Is(err, errDeclined) || stored(remote) != 3 || !strings.Contains(d.err.String(), "its registration") {
		t.Fatal(err, d.err)
	}
	for _, bad := range []string{service.NewID("obs"), "../../identity.json"} {
		if err := d.fail(t, "node", "forget", "pi", "--yes", "--observation", bad); !errors.Is(err, port.ErrNotFound) {
			t.Fatal(err)
		}
	}
	d.in = strings.NewReader("yes\n")
	if out := d.run(t, "node", "forget", "pi", "--observation", ids[2]); stored(remote) != 2 || !strings.Contains(out, "still registered") {
		t.Fatal(out)
	}
	var result model.ForgetResult
	if err := json.Unmarshal([]byte(d.run(t, "node", "forget", "PI", "--yes", "--json")), &result); err != nil || result != (model.ForgetResult{NodeID: remote, Alias: "pi", Observations: 2, Registration: true}) {
		t.Fatal(result, err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("observation directory left behind", err)
	}
	d.fail(t, "node", "forget", "pi", "--yes")

	// This device keeps its registration and permanent ID.
	before, _ := d.nodes.Storage.Identity(ctx)
	if out := d.run(t, "node", "forget", "desk", "--yes"); !strings.Contains(out, `"desk" is still registered`) || !strings.Contains(d.err.String(), "permanent ID stay") {
		t.Fatal(out, d.err)
	}
	if after, err := d.nodes.Storage.Identity(ctx); err != nil || after != before || stored(before.ID) != 0 {
		t.Fatal(after, err)
	}
	d.run(t, "node", "observe")
}

func TestImportWarnsAboutFutureObservation(t *testing.T) {
	for ahead, warn := range map[time.Duration]bool{3 * time.Hour: true, 5 * time.Minute: false, -3 * time.Hour: false} {
		pi := newDevice(t, hostState("linux", "arm64", 1500, time.Now().Add(ahead)))
		path := filepath.Join(t.TempDir(), "pi.json")
		pi.run(t, "node", "add", "pi")
		pi.run(t, "node", "export", "--out", path)
		reader := newDevice(t, model.NetworkState{})
		reader.run(t, "node", "import", path)
		if got := strings.Contains(reader.err.String(), "node forget"); got != warn {
			t.Errorf("%s: %q", ahead, reader.err)
		}
	}
}

// Whatever the CLI exports, another installation can import.
func TestLargeExportsAreImportable(t *testing.T) {
	for _, interfaces := range []int{255, 256, 257, 400} {
		state := hostState("linux", "arm64", 1500, time.Now())
		for i := len(state.Interfaces); i < interfaces; i++ {
			iface := model.NetworkInterface{Name: fmt.Sprintf("veth%d<&>\u202e", i), MTU: 1500}
			for a := range 300 {
				iface.Addresses = append(iface.Addresses, model.IPAddress{CIDR: fmt.Sprintf("2001:db8:%x::%x/64", i, a)})
			}
			state.Interfaces = append(state.Interfaces, iface)
		}
		d := newDevice(t, state)
		d.run(t, "node", "add", "server")
		dir := t.TempDir()
		basic, detail := filepath.Join(dir, "basic.json"), filepath.Join(dir, "detail.json")
		out := d.run(t, "node", "export", "--out", basic)
		if strings.Contains(out, "Not collected: links (truncated)") != (interfaces > 256) {
			t.Error(interfaces, out)
		}
		d.run(t, "node", "export", "--out", detail, "--detail", "--yes")
		for _, path := range []string{basic, detail} {
			if info, err := os.Stat(path); err != nil || info.Size() > service.MaxObservationBytes {
				t.Fatal(info, err)
			}
		}
		newDevice(t, model.NetworkState{}).run(t, "node", "import", basic, detail)
	}
}

func TestInvalidExportWritesNothing(t *testing.T) {
	d := newDevice(t, hostState("not a platform", "arm64", 1500, time.Now()))
	d.run(t, "node", "add", "pi")
	path := filepath.Join(t.TempDir(), "out.json")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.fail(t, "node", "export", "--force", "--out", path); !strings.Contains(err.Error(), "/source/os") {
		t.Fatal(err)
	}
	d.fail(t, "node", "export")
	if data, _ := os.ReadFile(path); string(data) != "keep" {
		t.Fatalf("%s", data)
	}
	if _, err := os.Stat(filepath.Join(d.root, "exports")); err == nil {
		t.Fatal("created an export directory for a refused export")
	}
}

func TestNodeCommandErrors(t *testing.T) {
	d := newDevice(t, hostState("linux", "arm64", 1500, time.Now()))
	for _, args := range [][]string{
		{}, {"unknown"}, {"add"}, {"add", "a", "b"}, {"add", "a", "--id", "1"}, {"rename", "a"}, {"rename", "none", "b"},
		{"group", "a"}, {"group", "a", "b", "--clear"}, {"list", "x"}, {"observe"}, {"export"}, {"export", "--yes"},
		{"import"}, {"compare", "a"}, {"compare", "a", "b", "--max-skew", "0s"}, {"comparisons", "--limit", "0"},
		{"forget"}, {"forget", "a", "b"}, {"forget", "none", "--yes"},
	} {
		d.fail(t, append([]string{"node"}, args...)...)
	}
	if entries, _ := os.ReadDir(filepath.Join(d.root, "node", "observations")); len(entries) != 0 {
		t.Fatal(entries)
	}
	if out := d.run(t, "node", "list", "--json"); strings.TrimSpace(out) != "[]" {
		t.Fatal(out)
	}
}
