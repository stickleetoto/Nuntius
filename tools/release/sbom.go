package main

import (
	"encoding/json"
	"fmt"
	"runtime/debug"
	"strings"
	"time"

	"nuntius/internal/release"
)

type component struct {
	Type       string     `json:"type"`
	Ref        string     `json:"bom-ref"`
	Name       string     `json:"name"`
	Version    string     `json:"version,omitempty"`
	PURL       string     `json:"purl,omitempty"`
	Hashes     []hash     `json:"hashes,omitempty"`
	Properties []property `json:"properties,omitempty"`
}

type hash struct {
	Algorithm string `json:"alg"`
	Content   string `json:"content"`
}

type property struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type dependency struct {
	Ref       string   `json:"ref"`
	DependsOn []string `json:"dependsOn"`
}

// componentList describes the release in CycloneDX 1.5. The modules come from
// the build record inside the program, not from go.mod. All targets are built
// from the same modules.
func componentList(p release.Provenance, info *debug.BuildInfo) ([]byte, error) {
	program := component{Type: "application", Ref: "nuntius", Name: "nuntius", Version: p.Version, Properties: []property{{"nuntius:commit", p.Commit}}}
	std := "pkg:golang/stdlib@v" + strings.TrimPrefix(p.GoVersion, "go")
	components := []component{{Type: "library", Ref: std, Name: "stdlib", Version: strings.TrimPrefix(p.GoVersion, "go"), PURL: std}}
	uses := []string{std}
	for _, module := range info.Deps {
		if module.Replace != nil {
			module = module.Replace
		}
		purl := fmt.Sprintf("pkg:golang/%s@%s", module.Path, module.Version)
		components = append(components, component{Type: "library", Ref: purl, Name: module.Path, Version: module.Version, PURL: purl})
		uses = append(uses, purl)
	}
	for _, b := range p.Binaries {
		components = append(components, component{
			Type: "file", Ref: b.OS + "/" + b.Arch, Name: release.BinaryName(b.OS), Hashes: []hash{{"SHA-256", b.SHA256}},
			Properties: []property{{"nuntius:platform", b.OS + "/" + b.Arch}, {"nuntius:archive", b.Archive}},
		})
	}
	document := map[string]any{
		"$schema":      "http://cyclonedx.org/schema/bom-1.5.schema.json",
		"bomFormat":    "CycloneDX",
		"specVersion":  "1.5",
		"version":      1,
		"metadata":     map[string]any{"timestamp": p.CommitDate.Format(time.RFC3339), "component": program},
		"components":   components,
		"dependencies": []dependency{{Ref: "nuntius", DependsOn: uses}},
	}
	data, err := json.MarshalIndent(document, "", "  ")
	return append(data, '\n'), err
}
