package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/storage/jsonstore"
)

type environmentStub struct{}

func (environmentStub) InspectEnvironment(_ context.Context, show bool) (model.EnvironmentReport, error) {
	return model.EnvironmentReport{Links: []model.Link{{Name: "wlan0", WiFi: &model.WiFi{SSID: "private", BSSID: "secret"}}}}, nil
}

func TestEnvironmentAndHistoryTools(t *testing.T) {
	ctx := context.Background()
	store := jsonstore.New(t.TempDir())
	for i := 1; i <= 2; i++ {
		if err := store.Record(ctx, model.WatchBatch{ObservedAt: time.Unix(int64(i), 0), Events: []model.WatchEvent{{Category: "dns"}}}); err != nil {
			t.Fatal(err)
		}
	}
	server := New(Dependencies{Environment: service.EnvironmentService{Probe: environmentStub{}}, Watch: service.WatchService{History: store}})
	defs := map[string]bool{}
	for _, tool := range toolDefinitions() {
		defs[tool["name"].(string)] = true
	}
	if !defs["nuntius_env"] || !defs["nuntius_history"] {
		t.Fatal(defs)
	}
	result, err := server.callTool(ctx, json.RawMessage(`{"name":"nuntius_env"}`))
	data, _ := json.Marshal(result)
	if err != nil || result["isError"] != false || strings.Contains(string(data), "secret") || strings.Contains(string(data), "private") {
		t.Fatal(string(data), err)
	}
	result, err = server.callTool(ctx, json.RawMessage(`{"name":"nuntius_history","arguments":{"limit":1}}`))
	if err != nil || result["isError"] != false {
		t.Fatal(result, err)
	}
	batches := result["structuredContent"].(map[string]any)["batches"].([]model.WatchBatch)
	if len(batches) != 1 || batches[0].ObservedAt.Unix() != 2 {
		t.Fatal(batches)
	}
	for _, raw := range []string{
		`{"name":"nuntius_env","arguments":{"show_wifi":true}}`,
		`{"name":"nuntius_history","arguments":{"limit":0}}`,
		`{"name":"nuntius_history","arguments":{"limit":1.5}}`,
		`{"name":"nuntius_history","arguments":{"limit":null}}`,
		`{"name":"nuntius_history","arguments":{"limit":101}}`,
	} {
		if _, err := server.callTool(ctx, json.RawMessage(raw)); err == nil {
			t.Fatal(raw)
		}
	}
}
