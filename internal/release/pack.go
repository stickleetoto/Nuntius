package release

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io/fs"
	"slices"
	"time"
)

// Entry is one file of an archive. Programs are executable, documents are not.
type Entry struct {
	Name       string
	Data       []byte
	Executable bool
}

func (e Entry) mode() fs.FileMode {
	if e.Executable {
		return 0o755
	}
	return 0o644
}

// Pack returns the same bytes for the same input on every machine: entries are
// sorted and carry one time, one owner and fixed modes.
func Pack(goos, folder string, entries []Entry, date time.Time) ([]byte, error) {
	entries = slices.Clone(entries)
	slices.SortFunc(entries, func(a, b Entry) int { return bytes.Compare([]byte(a.Name), []byte(b.Name)) })
	date = date.UTC().Truncate(time.Second)
	if goos == "windows" {
		return packZip(folder, entries, date)
	}
	return packTar(folder, entries, date)
}

func packTar(folder string, entries []Entry, date time.Time) ([]byte, error) {
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	archive := tar.NewWriter(compressed)
	write := func(header tar.Header, data []byte) error {
		header.ModTime, header.Uname, header.Gname, header.Format = date, "root", "root", tar.FormatUSTAR
		if err := archive.WriteHeader(&header); err != nil {
			return err
		}
		_, err := archive.Write(data)
		return err
	}
	if err := write(tar.Header{Typeflag: tar.TypeDir, Name: folder + "/", Mode: 0o755}, nil); err != nil {
		return nil, err
	}
	for _, e := range entries {
		header := tar.Header{Typeflag: tar.TypeReg, Name: folder + "/" + e.Name, Mode: int64(e.mode()), Size: int64(len(e.Data))}
		if err := write(header, e.Data); err != nil {
			return nil, err
		}
	}
	err := errors.Join(archive.Close(), compressed.Close())
	return out.Bytes(), err
}

func packZip(folder string, entries []Entry, date time.Time) ([]byte, error) {
	var out bytes.Buffer
	archive := zip.NewWriter(&out)
	for _, e := range entries {
		header := &zip.FileHeader{Name: folder + "/" + e.Name, Method: zip.Deflate, Modified: date}
		header.SetMode(e.mode())
		file, err := archive.CreateHeader(header)
		if err != nil {
			return nil, err
		}
		if _, err := file.Write(e.Data); err != nil {
			return nil, err
		}
	}
	err := archive.Close()
	return out.Bytes(), err
}
