package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

var ctx = context.Background()

func create(t *testing.T) (archive string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	if err := os.WriteFile(log, []byte("complete\npartly wri"), 0o600); err != nil {
		t.Fatal(err)
	}
	archive = filepath.Join(dir, "a.tar.gz")
	files := []File{{Name: "config.json", Data: []byte("{}"), Size: 2}, {Name: "a/b/log", Path: log, Size: 9}, {Name: "empty"}}
	m, err := Create(ctx, archive, files, Manifest{CreatedAt: time.Unix(1, 0).UTC(), ContainsKeys: true})
	if err != nil || len(m.Files) != 3 || m.Bytes() != 11 {
		t.Fatal(m, err)
	}
	return archive
}

func TestRestoreReturnsTheSameFiles(t *testing.T) {
	archive, dir := create(t), filepath.Join(t.TempDir(), "new", "home")
	m, err := Restore(ctx, archive, dir)
	if err != nil || !m.ContainsKeys || !m.CreatedAt.Equal(time.Unix(1, 0)) {
		t.Fatal(m, err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "a", "b", "log")); err != nil || string(data) != "complete\n" {
		t.Fatalf("%q %v", data, err)
	}
	if runtime.GOOS != "windows" {
		for _, path := range []string{archive, filepath.Join(dir, "config.json"), dir} {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0o077 != 0 {
				t.Fatal(path, info.Mode(), err)
			}
		}
	}
	if _, err := Restore(ctx, archive, dir); err == nil {
		t.Fatal("restored over existing data")
	}
	if _, err := Create(ctx, archive, nil, Manifest{}); err == nil {
		t.Fatal("replaced an archive")
	}
}

func TestDamagedArchiveRestoresNothing(t *testing.T) {
	data, err := os.ReadFile(create(t))
	if err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	try := func(name string, content []byte) {
		t.Helper()
		path := filepath.Join(t.TempDir(), "x")
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Restore(ctx, path, filepath.Join(parent, "home"))
		left, _ := os.ReadDir(parent)
		if err == nil || len(left) != 0 {
			t.Fatal(name, err, left)
		}
	}
	for _, size := range []int{0, 1, len(data) / 4, len(data) / 2, len(data) * 3 / 4} {
		try("cut", data[:size])
	}
	for _, name := range []string{"../escape", "/absolute", "a/../../b", "a\\..\\..\\b", "C:/x"} {
		if name[0] == 'a' && name[1] == '\\' && runtime.GOOS != "windows" {
			continue // an ordinary file name there
		}
		try(name, pack(t, name, `{"schema_version":1,"files":[]}`))
	}
	try("changed file", pack(t, "a", `{"schema_version":1,"files":[{"name":"a","size":1,"sha256":"00"}]}`))
	try("future version", pack(t, "", `{"schema_version":2,"files":[]}`))
}

func pack(t *testing.T, name, manifest string) []byte {
	t.Helper()
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	archive := tar.NewWriter(compressed)
	for _, f := range [][2]string{{name, "x"}, {manifestName, manifest}} {
		if f[0] == "" {
			continue
		}
		if err := archive.WriteHeader(&tar.Header{Name: f[0], Typeflag: tar.TypeReg, Size: int64(len(f[1])), Mode: 0o600}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(f[1])); err != nil {
			t.Fatal(err)
		}
	}
	archive.Close()
	compressed.Close()
	return out.Bytes()
}
