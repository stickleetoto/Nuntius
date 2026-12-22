package cli

import (
	"testing"
	"time"
)

func TestParseOptions(t *testing.T) {
	o, err := parseOptions([]string{"a", "--limit=5", "--wait", "3s", "--save", "b"}, []string{"--limit", "--wait"}, []string{"--save"})
	if err != nil || len(o.args) != 2 || !o.flags["--save"] {
		t.Fatal(o, err)
	}
	if n, err := o.integer("--limit", 1, 1, 10); err != nil || n != 5 {
		t.Fatal(n, err)
	}
	if d, err := o.duration("--wait", time.Second, time.Second, time.Minute); err != nil || d != 3*time.Second {
		t.Fatal(d, err)
	}
	if _, err := o.integer("--limit", 1, 1, 4); err == nil {
		t.Fatal("range ignored")
	}
	for _, args := range [][]string{{"--limit"}, {"--limit="}, {"--limit=1", "--limit=2"}, {"--other"}, {"--save=yes"}} {
		if _, err := parseOptions(args, []string{"--limit"}, []string{"--save"}); err == nil {
			t.Errorf("accepted %q", args)
		}
	}
}
