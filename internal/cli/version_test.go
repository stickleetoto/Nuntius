package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"testing"

	"nuntius/pkg/version"
)

func TestVersionOutput(t *testing.T) {
	var out bytes.Buffer
	app := &App{out: &out}
	if err := app.Run(context.Background(), []string{"version"}); err != nil || out.String() != version.Version+"\n" {
		t.Fatalf("plain output changed: %q %v", out.String(), err)
	}
	out.Reset()
	if err := app.Run(context.Background(), []string{"version", "--json"}); err != nil {
		t.Fatal(err)
	}
	var info map[string]any
	if err := json.Unmarshal(out.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info["version"] != version.Version || info["go_version"] != runtime.Version() || info["platform"] != runtime.GOOS+"/"+runtime.GOARCH {
		t.Fatalf("unexpected build description: %v", info)
	}
}
