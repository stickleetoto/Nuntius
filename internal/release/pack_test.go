package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"testing"
	"time"
)

func TestPackIsDeterministic(t *testing.T) {
	date := time.Unix(1_700_000_001, 500)
	a := []Entry{{Name: "nuntius", Data: []byte("program"), Executable: true}, {Name: "README.md", Data: []byte("text")}}
	b := []Entry{a[1], a[0]}
	for _, goos := range []string{"linux", "windows"} {
		first, err := Pack(goos, "folder", a, date)
		if err != nil {
			t.Fatal(err)
		}
		second, err := Pack(goos, "folder", b, date.In(time.FixedZone("x", 3600)))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(first, second) {
			t.Errorf("%s: order or time zone changed the archive", goos)
		}
		name := ArchiveName("1.0.0", goos, "amd64")
		if data, err := Extract(name, first, "folder/nuntius"); err != nil || string(data) != "program" {
			t.Errorf("%s: %q, %v", goos, data, err)
		}
		if _, err := Extract(name, first, "folder/missing"); err == nil {
			t.Errorf("%s: found a missing file", goos)
		}
		if _, err := Extract(name, first[:len(first)/2], "folder/nuntius"); err == nil {
			t.Errorf("%s: read a truncated archive", goos)
		}
	}
}

func TestPackHidesTheBuildMachine(t *testing.T) {
	date := time.Unix(1_700_000_000, 0).UTC()
	data, err := Pack("linux", "folder", []Entry{{Name: "nuntius", Executable: true}, {Name: "README.md"}}, date)
	if err != nil {
		t.Fatal(err)
	}
	compressed, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if !compressed.ModTime.IsZero() || compressed.Name != "" {
		t.Fatalf("gzip header has a time or name: %+v", compressed.Header)
	}
	modes := map[string]int64{}
	for archive := tar.NewReader(compressed); ; {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if header.Uid != 0 || header.Gid != 0 || header.Uname != "root" || !header.ModTime.Equal(date) {
			t.Errorf("entry depends on the machine: %+v", header)
		}
		modes[header.Name] = header.Mode
	}
	if modes["folder/"] != 0o755 || modes["folder/nuntius"] != 0o755 || modes["folder/README.md"] != 0o644 || len(modes) != 3 {
		t.Fatalf("wrong entries: %v", modes)
	}
}
