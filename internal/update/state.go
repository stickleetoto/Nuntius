package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
)

// StateSchemas holds the newest format this version reads, by directory below
// the state root. A release repeats it in its provenance, so an older program
// can tell whether a newer one still fits, and the other way round.
//
// A file without a top-level schema_version has format 1. A version that
// changes any file so that older ones cannot read it writes the next number
// there and raises the number of the directory here.
var StateSchemas = map[string]int{"agent": 1, "checks": 1, "history": 1, "hub": 1, "node": 1, "snapshots": 1}

// configDirs hold settings and identities as direct files. Their
// subdirectories, and all other directories, hold records.
var configDirs = []string{"agent", "checks", "hub", "node"}

func schemaOf(data []byte) (int, error) {
	var header struct {
		Version int `json:"schema_version"`
	}
	err := json.Unmarshal(data, &header)
	return max(header.Version, 1), err
}

// configFiles returns slash-separated paths below home.
func configFiles(home string) ([]string, error) {
	var files []string
	for _, dir := range configDirs {
		entries, err := readDir(filepath.Join(home, dir))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if ext := filepath.Ext(entry.Name()); entry.Type().IsRegular() && (ext == ".json" || ext == ".pem") {
				files = append(files, path.Join(dir, entry.Name()))
			}
		}
	}
	return files, nil
}

func readDir(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

// recordName matches records whose name starts with their time.
var recordName = regexp.MustCompile(`^(batch-)?[0-9]{8}T[0-9]{6}\.`)

// walkFormats calls visit for JSON files below dir, a slash-separated path. Of
// records in time order it reads the newest ones, until one has format limit
// or less: a hub can hold hundreds of thousands.
func walkFormats(home, dir string, limit int, visit func(name string, schema int, damaged error)) error {
	entries, err := readDir(filepath.Join(home, filepath.FromSlash(dir)))
	if err != nil {
		return err
	}
	slices.Reverse(entries)
	enough := false
	for _, entry := range entries {
		name := path.Join(dir, entry.Name())
		if entry.IsDir() {
			if err := walkFormats(home, name, limit, visit); err != nil {
				return err
			}
			continue
		}
		record := recordName.MatchString(entry.Name())
		if !entry.Type().IsRegular() || path.Ext(name) != ".json" || record && enough {
			continue
		}
		data, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(name)))
		if errors.Is(err, os.ErrNotExist) {
			continue // a running service removed it
		}
		if err != nil {
			return err
		}
		schema, damaged := schemaOf(data)
		enough = enough || record && damaged == nil && schema <= limit
		visit(name, schema, damaged)
	}
	return nil
}

// scanState returns the newest format in use by directory. Damaged files have
// no format. They were unreadable before the update and do not get worse.
func scanState(home string) (map[string]int, error) {
	found := map[string]int{}
	files, err := configFiles(home)
	if err != nil {
		return nil, err
	}
	for _, name := range files {
		found[path.Dir(name)] = 1
	}
	for dir, limit := range StateSchemas {
		err := walkFormats(home, dir, limit, func(_ string, schema int, damaged error) {
			if damaged == nil {
				found[dir] = max(found[dir], schema)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

// damagedFiles returns the settings that are not valid JSON.
func damagedFiles(home string) ([]string, error) {
	files, err := configFiles(home)
	if err != nil {
		return nil, err
	}
	var damaged []string
	for _, name := range files {
		if path.Ext(name) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		if _, err := schemaOf(data); err != nil {
			damaged = append(damaged, name)
		}
	}
	return damaged, nil
}

// newerFiles returns the files that a version with these formats cannot read.
func newerFiles(home string, supported map[string]int) ([]string, error) {
	var newer []string
	for dir, limit := range supported {
		err := walkFormats(home, dir, limit, func(name string, schema int, damaged error) {
			if damaged == nil && schema > limit {
				newer = append(newer, name)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(newer)
	return newer, nil
}

// unreadable lists state that a release with the given formats cannot read.
func unreadable(found, supported map[string]int) []string {
	var problems []string
	for dir, schema := range found {
		if newest, ok := supported[dir]; !ok {
			problems = append(problems, fmt.Sprintf("it does not know the existing %s data", dir))
		} else if schema > newest {
			problems = append(problems, fmt.Sprintf("it reads %s data up to format %d, but format %d is in use", dir, newest, schema))
		}
	}
	slices.Sort(problems)
	return problems
}
