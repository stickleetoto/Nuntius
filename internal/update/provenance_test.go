package update

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"nuntius/internal/release"
)

func TestProvenanceIsReportedSafely(t *testing.T) {
	ctx := context.Background()
	u := install(t, []byte("installed program"))
	source := healthyRelease(t, "1.0.0")
	changeProvenance(t, source, func(p *release.Provenance) { p.Modified = true })
	r, err := u.Check(ctx, source, unsigned)
	if err != nil || !r.Modified || len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "uncommitted changes") {
		t.Fatalf("got %v, %+v", err, r)
	}
	for what, change := range map[string]func(p *release.Provenance){
		"invalid commit":           func(p *release.Provenance) { p.Commit = "\x1b[2J\nSignature  valid" },
		"cannot compare versions":  func(p *release.Provenance) { p.Version = "1.0.0\nSignature  valid" },
		"instead of nuntius-1.0.0": func(p *release.Provenance) { p.Binaries[0].Archive = "x\nSignature  valid" },
	} {
		source := healthyRelease(t, "1.0.0")
		changeProvenance(t, source, change)
		if r, err := u.Check(ctx, source, unsigned); err == nil || !strings.Contains(err.Error(), what) || strings.ContainsAny(err.Error()+r.Commit+r.To, "\x1b\n") {
			t.Errorf("want %q, got %v, %+v", what, err, r)
		}
	}
}

// changeProvenance keeps the checksum list valid, as the author of an unsigned
// release could.
func changeProvenance(t *testing.T, dir string, change func(*release.Provenance)) {
	t.Helper()
	r, err := release.Open(dir, "")
	if err != nil {
		t.Fatal(err)
	}
	change(&r.Provenance)
	data, err := r.Provenance.Encode()
	if err != nil {
		t.Fatal(err)
	}
	r.Sums[release.ProvenanceFile] = release.Sum(data)
	writeFile(t, filepath.Join(dir, release.ProvenanceFile), data, 0o644)
	writeFile(t, filepath.Join(dir, release.SumsFile), r.Sums.Encode(), 0o644)
}
