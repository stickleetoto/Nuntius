package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"nuntius/internal/core/model"
)

func TestTerminalWriterEscapesControlCharacters(t *testing.T) {
	var out bytes.Buffer
	n, err := fmt.Fprintf(terminalWriter{&out}, "거실\tpi \x1b[2J \r \u009b \u202e \U000e0041 \xff\n")
	want := "거실\tpi \\u001b[2J \\u000d \\u009b \\u202e \\udb40\\udc41 \\xff\n"
	if err != nil || n == 0 || out.String() != want {
		t.Fatalf("%d %v %q", n, err, out.String())
	}

	out.Reset()
	name := "a\x7f\u009b\u202e\U000e0041b"
	if err := json.NewEncoder(terminalWriter{&out}).Encode(name); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got != name || bytes.ContainsAny(out.Bytes(), "\x7f\u009b") {
		t.Fatalf("%q %v", out.String(), err)
	}
}

// A crafted file name must not reach the terminal as is.
func TestImportErrorsEscapeFileNames(t *testing.T) {
	d := newDevice(t, model.NetworkState{})
	path := filepath.Join(t.TempDir(), "a\x1b[2J\nb.json")
	// Windows refuses such a name, which leads to an error with the same text.
	_ = os.WriteFile(path, []byte("{}"), 0o600)
	d.fail(t, "node", "import", path)
	if text := d.err.String(); strings.ContainsRune(text, 0x1b) || strings.Count(text, "\n") != 1 || !strings.Contains(text, `a\u001b[2J\u000ab.json`) {
		t.Fatalf("%q", d.err)
	}
}
