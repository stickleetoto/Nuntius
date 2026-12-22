package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestHistoryCLI(t *testing.T) {
	t.Setenv("NUNTIUS_HOME", t.TempDir())
	var out bytes.Buffer
	a, err := New(&out, &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--limit", "101"}, {"--limit=0"}, {"--limit"}, {"--limit=1.5"}, {"--other"}} {
		if err := a.Run(context.Background(), append([]string{"history"}, args...)); err == nil {
			t.Fatal(args)
		}
	}
	if err := a.Run(context.Background(), []string{"history", "--limit=1", "--json"}); err != nil || strings.TrimSpace(out.String()) != "[]" {
		t.Fatal(err, out.String())
	}
	opts, err := parseWatchArgs([]string{"--record", "--dns"})
	if err != nil || !opts.RecordHistory || opts.AutoSnapshot {
		t.Fatal(err, opts)
	}
}
