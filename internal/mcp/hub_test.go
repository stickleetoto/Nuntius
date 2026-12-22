package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"nuntius/internal/core/model"
)

func TestHubNodesTool(t *testing.T) {
	server := New(Dependencies{HubNodes: func(context.Context) ([]model.HubNodeStatus, error) {
		return []model.HubNodeStatus{{Node: model.Node{Alias: "pi"}, Connection: model.ConnectionMissing}}, nil
	}})
	result, err := call(t, server, "nuntius_hub_nodes", `{}`)
	data, _ := json.Marshal(result)
	if err != nil || result["isError"] != false || !strings.Contains(string(data), `missing`) {
		t.Fatalf("%v %s", err, data)
	}
	if _, err := call(t, server, "nuntius_hub_nodes", `{"revoke":"pi"}`); err == nil {
		t.Fatal("unknown argument accepted")
	}
	if result, err := call(t, New(Dependencies{}), "nuntius_hub_nodes", `{}`); err != nil || result["isError"] != true {
		t.Fatal(result, err)
	}
}
