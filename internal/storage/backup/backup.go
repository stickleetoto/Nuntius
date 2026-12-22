// Package backup writes files to one compressed archive and restores them.
package backup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

const (
	version = 1
	// manifestName is the last entry, so an archive without it is incomplete.
	manifestName  = "nuntius-backup.json"
	maxManifest   = 64 << 20
	directoryMode = 0o700
)

// File is one file to store: Data, or the first Size bytes of Path.
type File struct {
	Name string
	Path string
	Size int64
	Data []byte
}

type Entry struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	Version   int       `json:"schema_version"`
	CreatedAt time.Time `json:"created_at"`
	// ContainsKeys warns that whoever has the archive can act as the hub.
	ContainsKeys bool    `json:"contains_keys"`
	Files        []Entry `json:"files"`
}

func (m Manifest) Bytes() (total int64) {
	for _, f := range m.Files {
		total += f.Size
	}
	return total
}

// Create writes a new archive that only the current user can read. It never
// replaces a file.
func Create(ctx context.Context, path string, files []File, m Manifest) (_ Manifest, err error) {
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return m, err
	}
	defer func() {
		if err = errors.Join(err, out.Close()); err != nil {
			err = errors.Join(err, os.Remove(path))
		}
	}()
	compressed := gzip.NewWriter(out)
	archive := tar.NewWriter(compressed)
	m.Version, m.Files = version, make([]Entry, 0, len(files))
	for _, f := range files {
		sum, err := add(ctx, archive, f, m.CreatedAt)
		if err != nil {
			return m, fmt.Errorf("%s: %w", f.Name, err)
		}
		m.Files = append(m.Files, Entry{Name: f.Name, Size: f.Size, SHA256: sum})
	}
	data, err := json.Marshal(m)
	if err != nil {
		return m, err
	}
	if _, err := add(ctx, archive, File{Name: manifestName, Data: data, Size: int64(len(data))}, m.CreatedAt); err != nil {
		return m, err
	}
	return m, errors.Join(archive.Close(), compressed.Close(), out.Sync())
}

func add(ctx context.Context, archive *tar.Writer, f File, at time.Time) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var in io.Reader = bytes.NewReader(f.Data)
	if f.Path != "" {
		file, err := os.Open(f.Path)
		if err != nil {
			return "", err
		}
		defer file.Close()
		in = file
	}
	if err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: f.Name, Size: f.Size, Mode: 0o600, ModTime: at}); err != nil {
		return "", err
	}
	sum := sha256.New()
	_, err := io.CopyN(io.MultiWriter(archive, sum), in, f.Size)
	return hex.EncodeToString(sum.Sum(nil)), err
}

// Restore unpacks an archive into dir, which must not exist or be empty. dir
// appears only when every file matches the manifest.
func Restore(ctx context.Context, path, dir string) (m Manifest, err error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return m, err
	}
	if len(entries) > 0 {
		return m, fmt.Errorf("%s is not empty", dir)
	}
	in, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer in.Close()
	parent := filepath.Dir(filepath.Clean(dir))
	if err := os.MkdirAll(parent, directoryMode); err != nil {
		return m, err
	}
	staged, err := os.MkdirTemp(parent, ".nuntius-restore-*")
	if err != nil {
		return m, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(staged)) }()
	if m, err = unpack(ctx, in, staged); err != nil {
		return m, fmt.Errorf("archive is damaged or incomplete: %w", err)
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return m, err
	}
	return m, os.Rename(staged, dir)
}

func unpack(ctx context.Context, in io.Reader, dir string) (m Manifest, err error) {
	compressed, err := gzip.NewReader(in)
	if err != nil {
		return m, err
	}
	var found []Entry
	for archive := tar.NewReader(compressed); ; {
		if err := ctx.Err(); err != nil {
			return m, err
		}
		header, err := archive.Next()
		if err != nil {
			if err == io.EOF {
				err = errors.New("no manifest")
			}
			return m, err
		}
		if header.Typeflag != tar.TypeReg || !fs.ValidPath(header.Name) || !filepath.IsLocal(filepath.FromSlash(header.Name)) {
			return m, fmt.Errorf("unexpected entry %q", header.Name)
		}
		if header.Name == manifestName {
			if err := json.NewDecoder(io.LimitReader(archive, maxManifest)).Decode(&m); err != nil {
				return m, err
			}
			break
		}
		sum, err := extract(archive, filepath.Join(dir, filepath.FromSlash(header.Name)))
		if err != nil {
			return m, err
		}
		found = append(found, Entry{Name: header.Name, Size: header.Size, SHA256: sum})
	}
	if m.Version != version {
		return m, fmt.Errorf("unsupported version %d", m.Version)
	}
	if !slices.Equal(found, m.Files) {
		return m, errors.New("files differ from the manifest")
	}
	return m, nil
}

func extract(in io.Reader, path string) (_ string, err error) {
	if err := os.MkdirAll(filepath.Dir(path), directoryMode); err != nil {
		return "", err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	sum := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, sum), in); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), out.Sync()
}
