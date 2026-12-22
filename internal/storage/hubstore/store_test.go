package hubstore

import (
	"context"
	"errors"
	"fmt"
	"nuntius/internal/core/port"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/pki"
)

var ctx = context.Background()

func TestInitHappensOnce(t *testing.T) {
	root := t.TempDir()
	s := New(root)
	if _, err := s.Authority(ctx); !errors.Is(err, ErrNotInitialized) {
		t.Fatal(err)
	}
	first, err := s.Init(ctx, Config{Hosts: []string{"hub.test"}, CertificateDays: 90})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Init(ctx, Config{CertificateDays: 1}); err == nil {
		t.Fatal("replaced an existing hub")
	}
	again, err := New(root).Authority(ctx)
	if err != nil || pki.Fingerprint(first.Certificate) != pki.Fingerprint(again.Certificate) {
		t.Fatal(err)
	}
	config, err := s.Config(ctx)
	if err != nil || config.CertificateDays != 90 || config.Hosts[0] != "hub.test" {
		t.Fatal(config, err)
	}
}

func TestFailedUpdateChangesNothing(t *testing.T) {
	s := New(t.TempDir())
	add := func(state *State) error {
		state.Nodes = append(state.Nodes, model.HubNode{State: model.HubNodeActive})
		return nil
	}
	if err := s.Update(ctx, add); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("refused")
	if err := s.Update(ctx, func(state *State) error { add(state); return refused }); !errors.Is(err, refused) {
		t.Fatal(err)
	}
	if state, err := s.State(ctx); err != nil || len(state.Nodes) != 1 {
		t.Fatal(state, err)
	}
}

func report(nodeID, observationID string, received int64) model.HubReport {
	return model.HubReport{ReceivedAt: time.Unix(received, 0).UTC(), Observation: model.Observation{ID: observationID, NodeID: nodeID}}
}

func TestReportsAreStoredOnce(t *testing.T) {
	s := New(t.TempDir())
	node, first, second := service.NewID("node"), service.NewID("obs"), service.NewID("obs")
	if stored, err := s.SaveReport(ctx, report(node, first, 100)); err != nil || !stored {
		t.Fatal(stored, err)
	}
	// The same observation arrives later after a lost acknowledgement.
	if stored, err := s.SaveReport(ctx, report(node, first, 200)); err != nil || stored {
		t.Fatal(stored, err)
	}
	changed := report(node, first, 300)
	changed.Observation.DNS.ServerCount = 5
	if _, err := s.SaveReport(ctx, changed); err == nil {
		t.Fatal("ID reuse accepted")
	}
	// The hub clock was set back. The new report must still count as newest.
	if stored, err := s.SaveReport(ctx, report(node, second, 50)); err != nil || !stored {
		t.Fatal(stored, err)
	}
	reports, err := s.Reports(ctx, node, 0)
	if err != nil || len(reports) != 2 || reports[0].Observation.ID != second || reports[1].ReceivedAt.Unix() != 100 {
		t.Fatal(reports, err)
	}
	if _, err := s.SaveReport(ctx, report("../../x", first, 1)); err == nil {
		t.Fatal("invalid node ID accepted")
	}
}

func TestAuditNewestFirstAcrossRotation(t *testing.T) {
	s := New(t.TempDir())
	for i := range 3 {
		if err := s.AppendAudit(ctx, model.AuditEntry{Action: fmt.Sprint("a", i)}); err != nil {
			t.Fatal(err)
		}
	}
	// Push the current file over the limit with a line that was cut off.
	f, err := os.OpenFile(s.path("audit.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("{\"action\":\"torn\n" + strings.Repeat(strings.Repeat(" ", 1023)+"\n", auditMaxBytes>>10))
	f.Close()
	if err := s.AppendAudit(ctx, model.AuditEntry{Action: "after"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.path("audit.1.jsonl")); err != nil {
		t.Fatal(err)
	}
	entries, err := s.Audit(ctx, 3)
	if err != nil || len(entries) != 3 || entries[0].Action != "after" || entries[1].Action != "a2" || entries[2].Action != "a1" {
		t.Fatal(entries, err)
	}
}

func TestAuditSurvivesTornLine(t *testing.T) {
	s := New(t.TempDir())
	if err := s.AppendAudit(ctx, model.AuditEntry{Action: "before"}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(s.path("audit.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(`{"action":"torn`)
	f.Close()
	if err := s.AppendAudit(ctx, model.AuditEntry{Action: "after"}); err != nil {
		t.Fatal(err)
	}
	entries, err := s.Audit(ctx, 10)
	if err != nil || len(entries) != 2 || entries[0].Action != "after" {
		t.Fatal(entries, err)
	}
}

func TestLongDamagedAuditLineIsSkipped(t *testing.T) {
	s := New(t.TempDir())
	if err := s.AppendAudit(ctx, model.AuditEntry{Action: "before"}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(s.path(auditFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(strings.Repeat("\x00", 70<<10))
	f.Close()
	if err := s.AppendAudit(ctx, model.AuditEntry{Action: "after"}); err != nil {
		t.Fatal(err)
	}
	if entries, err := s.Audit(ctx, 10); err != nil || len(entries) != 2 || entries[1].Action != "before" {
		t.Fatal(entries, err)
	}
}

func TestAuditKeepsNewestFiles(t *testing.T) {
	s := New(t.TempDir())
	const rotations = auditBackups + 2
	for i := range rotations + 1 {
		if err := s.AppendAudit(ctx, model.AuditEntry{Action: fmt.Sprint("a", i)}); err != nil {
			t.Fatal(err)
		}
		if i < rotations {
			f, err := os.OpenFile(s.path(auditFile), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			f.WriteString(strings.Repeat(" ", auditMaxBytes) + "\n")
			f.Close()
		}
	}
	entries, err := s.Audit(ctx, 100)
	if err != nil || len(entries) != auditBackups+1 {
		t.Fatal(len(entries), err)
	}
	for i, e := range entries {
		if want := fmt.Sprint("a", rotations-i); e.Action != want {
			t.Fatal(i, e.Action, want)
		}
	}
}

// On Windows the open file cannot be renamed, elsewhere it can. Neither may
// lose the new entries or an old file.
func TestAuditRotationWhileFileIsRead(t *testing.T) {
	s := New(t.TempDir())
	if err := s.AppendAudit(ctx, model.AuditEntry{Action: "old"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(s.path(auditFile), s.path(auditBackup(1))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.path(auditFile), []byte(strings.Repeat(" ", auditMaxBytes)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Open(s.path(auditFile))
	if err != nil {
		t.Fatal(err)
	}
	const added = auditBackups + 1
	for range added {
		if err := s.AppendAudit(ctx, model.AuditEntry{Action: "new"}); err != nil {
			t.Fatal(err)
		}
	}
	reader.Close()
	if err := s.AppendAudit(ctx, model.AuditEntry{Action: "last"}); err != nil {
		t.Fatal(err)
	}
	entries, err := s.Audit(ctx, 100)
	if err != nil || len(entries) != added+2 || entries[0].Action != "last" || entries[added+1].Action != "old" {
		t.Fatal(entries, err)
	}
	if numbers, err := s.auditNumbers(); err != nil || len(numbers) != 2 {
		t.Fatal("not rotated afterwards", numbers, err)
	}
}

func TestDamagedReportIsReplacedByTheDevice(t *testing.T) {
	s := New(t.TempDir())
	node := service.NewID("node")
	first, second := report(node, service.NewID("obs"), 100), report(node, service.NewID("obs"), 200)
	for _, r := range []model.HubReport{first, second} {
		if _, err := s.SaveReport(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob(s.path("reports/" + node + "/*" + second.Observation.ID + ".json"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	if err := os.WriteFile(files[0], []byte(`{"cut`), 0o600); err != nil {
		t.Fatal(err)
	}
	latest, err := s.Reports(ctx, node, 1)
	if !errors.As(err, new(*port.DamagedError)) || len(latest) != 1 || latest[0].Observation.ID != first.Observation.ID {
		t.Fatal(latest, err)
	}
	if stored, err := s.SaveReport(ctx, second); err != nil || !stored {
		t.Fatal(stored, err)
	}
	if all, err := s.Reports(ctx, node, 0); err != nil || len(all) != 2 {
		t.Fatal(all, err)
	}
}
