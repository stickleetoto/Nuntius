package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// StateSchemas holds the newest format this version reads, by directory below
// the state root. A release repeats it in its provenance, so an older program
// can tell whether a newer one still fits, and the other way round.
var StateSchemas = map[string]int{"hub": 1, "node": 1, "snapshots": 1}

// configDirs hold settings and identities. Their subdirectories, and all
// other directories, hold records that an update never touches.
var configDirs = []string{"agent", "hub", "node"}

func schemaOf(data []byte) (int, error) {
	var header struct {
		Version int `json:"schema_version"`
	}
	err := json.Unmarshal(data, &header)
	return header.Version, err
}

// configFiles returns slash-separated paths below home.
func configFiles(home string) ([]string, error) {
	var files []string
	for _, dir := range configDirs {
		entries, err := os.ReadDir(filepath.Join(home, dir))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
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

// scanState returns the newest format in use by directory.
func scanState(home string) (map[string]int, error) {
	found := map[string]int{}
	files, err := configFiles(home)
	if err != nil {
		return nil, err
	}
	for _, name := range files {
		if path.Ext(name) != ".json" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		schema, err := schemaOf(data)
		if err != nil {
			return nil, fmt.Errorf("%s is damaged: %w", name, err)
		}
		if schema > 0 {
			found[path.Dir(name)] = max(found[path.Dir(name)], schema)
		}
	}
	snapshots, err := filepath.Glob(filepath.Join(home, "snapshots", "*.json"))
	if err != nil {
		return nil, err
	}
	for _, name := range snapshots {
		// The snapshot store skips damaged files too.
		if data, err := os.ReadFile(name); err == nil {
			if schema, err := schemaOf(data); err == nil && schema > 0 {
				found["snapshots"] = max(found["snapshots"], schema)
			}
		}
	}
	return found, nil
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
