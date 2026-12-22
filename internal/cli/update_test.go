package cli

import (
	"context"
	"strings"
	"testing"

	"nuntius/internal/release"
)

func TestUpdateCheckNamesUnsignedRelease(t *testing.T) {
	app, _, out := serviceApp(t)
	dir := t.TempDir()
	if err := release.Write(dir, release.Provenance{Version: "99.0.0", Commit: "abc"}, nil); err != nil {
		t.Fatal(err)
	}
	err := app.Run(context.Background(), []string{"update", "check", dir})
	if err == nil || !strings.Contains(err.Error(), "2 problem(s)") {
		t.Fatalf("got %v", err)
	}
	for _, want := range []string{"the release is unsigned", "not signed", "no program for"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if err := app.Run(context.Background(), []string{"update", "apply", dir, "--allow-unsigned"}); err == nil || !strings.Contains(err.Error(), "was not started") {
		t.Fatalf("got %v", err)
	}
	if err := app.Run(context.Background(), []string{"update", "rollback"}); err == nil || !strings.Contains(err.Error(), "no previous version") {
		t.Fatalf("got %v", err)
	}
}

func TestUpdateRejectsBadArguments(t *testing.T) {
	app, _, _ := serviceApp(t)
	for _, args := range []string{"", "check", "check a b", "download", "apply x --health-wait 0s", "check x --health-wait 5s", "rollback x"} {
		if err := app.Run(context.Background(), append([]string{"update"}, strings.Fields(args)...)); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
