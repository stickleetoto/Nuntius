package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/storage/nodestore"
)

func TestCheckTools(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	nodes, checks := nodestore.New(root), nodestore.NewChecks(root)
	probe := &recordingProbe{}
	budget := service.Budget{Slots: checks}
	targets := service.TargetService{Storage: checks}
	traces := service.TraceService{Storage: checks, Nodes: nodes}
	server := New(Dependencies{
		Traces: traces,
		Checks: service.CheckService{Targets: targets, Path: service.PathService{Probe: probe}, Nodes: nodes, Budget: budget},
	})
	if _, err := targets.Add(ctx, model.TargetProfile{Name: "web", Host: "127.0.0.1", Checks: []string{"trace"}}); err != nil {
		t.Fatal(err)
	}
	for i, address := range []string{"192.0.2.1", "192.0.2.2"} {
		trace := model.TraceResult{Target: "service.example", Hops: []model.TraceHop{{Hop: 1, Address: address}}}
		if _, err := traces.Save(ctx, trace, []string{"before", "after"}[i]); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ name, arguments, want string }{
		{"nuntius_targets", `{}`, `"host":"127.0.0.1"`},
		{"nuntius_check", `{"target":"web"}`, `"check":"trace"`},
		{"nuntius_traces", `{"limit":1}`, `"name":"after"`},
		{"nuntius_saved_trace", `{"trace":"before"}`, `"address":"192.0.2.1"`},
		{"nuntius_trace_diff", `{"from":"before","to":"after"}`, `"before_address":"192.0.2.1"`},
	} {
		result, err := call(t, server, tc.name, tc.arguments)
		data, _ := json.Marshal(result["structuredContent"])
		if err != nil || result["isError"] != false || !strings.Contains(string(data), tc.want) {
			t.Errorf("%s: %v %s", tc.name, err, data)
		}
	}

	// Hosts, paths and extra arguments never lead to a measurement.
	probe.addresses = nil
	for _, target := range []string{"127.0.0.1", "service.example", "../targets.json"} {
		result, err := call(t, server, "nuntius_check", `{"target":"`+target+`"}`)
		if err != nil || result["isError"] != true {
			t.Errorf("%s: %v %v", target, result, err)
		}
	}
	for name, arguments := range map[string]string{
		"nuntius_check":       `{"target":"web","host":"192.0.2.1"}`,
		"nuntius_targets":     `{"add":"x"}`,
		"nuntius_traces":      `{"limit":101}`,
		"nuntius_saved_trace": `{}`,
		"nuntius_trace_diff":  `{"from":"before"}`,
	} {
		if _, err := call(t, server, name, arguments); err == nil {
			t.Errorf("%s accepted %s", name, arguments)
		}
	}
	if len(probe.addresses) != 0 {
		t.Errorf("probed %v", probe.addresses)
	}
}
