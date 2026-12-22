package release

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Folder is the only top-level directory inside an archive.
func Folder(version, goos, arch string) string {
	return "nuntius-" + version + "-" + goos + "-" + arch
}

func ArchiveName(version, goos, arch string) string {
	if goos == "windows" {
		return Folder(version, goos, arch) + ".zip"
	}
	return Folder(version, goos, arch) + ".tar.gz"
}

func BinaryName(goos string) string {
	if goos == "windows" {
		return "nuntius.exe"
	}
	return "nuntius"
}

// Extract returns one regular file from an archive. Other entries are never
// written anywhere, so their names cannot escape a target directory.
func Extract(archive string, data []byte, name string) ([]byte, error) {
	var out []byte
	var err error
	if strings.HasSuffix(archive, ".zip") {
		out, err = extractZip(data, name)
	} else {
		out, err = extractTar(data, name)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", archive, err)
	}
	return out, nil
}

func extractZip(data []byte, name string) ([]byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, entry := range archive.File {
		if entry.Name != name || !entry.Mode().IsRegular() {
			continue
		}
		file, err := entry.Open()
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return readEntry(file)
	}
	return nil, fmt.Errorf("no file %s inside", name)
}

func extractTar(data []byte, name string) ([]byte, error) {
	compressed, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	archive := tar.NewReader(compressed)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("no file %s inside", name)
		}
		if err != nil {
			return nil, err
		}
		if header.Name == name && header.Typeflag == tar.TypeReg {
			return readEntry(archive)
		}
	}
}

func readEntry(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxFileSize+1))
	if err == nil && len(data) > maxFileSize {
		err = errors.New("file inside is too large")
	}
	return data, err
}
