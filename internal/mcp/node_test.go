package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/storage/nodestore"
)

func call(t *testing.T, s *Server, name, arguments string) (map[string]any, error) {
	t.Helper()
	return s.callTool(context.Background(), json.RawMessage(`{"name":"`+name+`","arguments":`+arguments+`}`))
}

func TestNodeTools(t *testing.T) {
	ctx := context.Background()
	store := nodestore.New(t.TempDir())
	nodes := service.NodeService{Storage: store, Observations: store}
	comparisons := service.ComparisonService{Nodes: nodes, Observations: store, Storage: store}
	server := New(Dependencies{Nodes: nodes, Comparisons: comparisons})

	var added []model.Node
	for _, name := range []string{"desk", "pi"} {
		node, err := nodes.Add(ctx, model.Node{ID: service.NewID("node"), Alias: name})
		if err != nil {
			t.Fatal(err)
		}
		added = append(added, node)
		o := service.BuildObservation(node.ID, model.NetworkState{CapturedAt: time.Unix(1000, 0), Hostname: "private-host", OS: "linux", Arch: "arm64"}, service.LinkFacts{}, model.DetailExtended)
		if _, err := store.SaveObservation(ctx, o); err != nil {
			t.Fatal(err)
		}
	}
	c, err := comparisons.Compare(ctx, "desk", "pi", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := comparisons.Save(ctx, c); err != nil {
		t.Fatal(err)
	}

	for name, arguments := range map[string]string{
		"nuntius_nodes":            `{}`,
		"nuntius_node_observation": `{"node":"pi"}`,
		"nuntius_node_comparisons": `{"limit":5}`,
	} {
		result, err := call(t, server, name, arguments)
		data, _ := json.Marshal(result)
		if err != nil || result["isError"] != false || !strings.Contains(string(data), added[1].ID) {
			t.Fatalf("%s: %v %s", name, err, data)
		}
		// Consent for a file does not extend to MCP clients.
		if strings.Contains(string(data), "private-host") {
			t.Fatalf("%s exposed extended detail: %s", name, data)
		}
	}

	// Paths and unregistered IDs are refused without touching the filesystem.
	for _, ref := range []string{"../identity.json", "/etc/passwd", `C:\\Windows`, service.NewID("node")} {
		result, err := call(t, server, "nuntius_node_observation", `{"node":"`+ref+`"}`)
		if err != nil || result["isError"] != true {
			t.Fatalf("%s: %v %v", ref, result, err)
		}
	}
	for name, arguments := range map[string]string{
		"nuntius_nodes":            `{"path":"/"}`,
		"nuntius_node_observation": `{"node":""}`,
		"nuntius_node_comparisons": `{"limit":101}`,
	} {
		if _, err := call(t, server, name, arguments); err == nil {
			t.Fatalf("%s accepted %s", name, arguments)
		}
	}
}

func TestToolListKeepsEarlierTools(t *testing.T) {
	defs := map[string]map[string]any{}
	for _, tool := range toolDefinitions() {
		name := tool["name"].(string)
		if defs[name] != nil {
			t.Fatalf("%s is listed twice", name)
		}
		defs[name] = tool["inputSchema"].(map[string]any)
	}
	for _, name := range strings.Fields("env history info dns routes ports connections snapshot list_snapshots show_snapshot diff doctor ping trace path watch_once nodes node_observation node_comparisons targets check traces saved_trace trace_diff") {
		if defs["nuntius_"+name]["type"] != "object" {
			t.Errorf("nuntius_%s is missing or has no object schema", name)
		}
	}
}
