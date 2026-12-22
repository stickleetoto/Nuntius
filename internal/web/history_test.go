package web

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/history"
	"nuntius/internal/storage/daylog"
)

func TestMeasurements(t *testing.T) {
	ctx := context.Background()
	store := history.New(t.TempDir())
	start := daylog.Day(time.Now().Add(-24 * time.Hour))
	id := nodeID(1)
	var batch []model.Measurement
	for i := range 30 {
		if i >= 12 && i < 24 {
			continue // no measurements in the second hour
		}
		m := model.Measurement{
			ID: fmt.Sprintf("msr-%032x", i), Series: model.Series{NodeID: id, Target: "web", Family: "ipv4", Metric: "echo_rtt", Unit: "ms"},
			At: start.Add(time.Duration(i) * 5 * time.Minute), IntervalSeconds: 300, Attempts: 4, Values: []float64{30, 10, 20}, Failures: map[string]int{"timeout": 1},
		}
		other := m
		other.ID, other.Family, other.IntervalSeconds = fmt.Sprintf("msr-%032x", 1000+i), "", 0
		batch = append(batch, m, other)
	}
	if _, err := store.AppendMeasurements(ctx, id, batch); err != nil {
		t.Fatal(err)
	}
	s := newTest(Options{Devices: oneDevice(), History: NewHubHistory(store)})
	between := url.Values{"from": {start.Format(time.RFC3339)}, "to": {start.Add(6 * time.Hour).Format(time.RFC3339)}}
	base := "/api/v1/devices/" + id
	if all := get(t, s, base+"/series?"+between.Encode(), 200)["series"].([]any); len(all) != 2 {
		t.Fatal(all)
	}
	between.Set("target", "web")
	between.Set("metric", "echo_rtt")
	between.Set("unit", "ms")
	between.Set("family", "ipv4")

	points := get(t, s, base+"/hourly?"+between.Encode(), 200)["points"].([]any)
	if len(points) != 2 {
		t.Fatalf("the empty hour must be absent: %d", len(points))
	}
	first, last := points[0].(map[string]any), points[1].(map[string]any)
	if first["attempts"] != 48.0 || first["successes"] != 36.0 || first["mean"] != 20.0 || first["missing_seconds"] != 0.0 || first["p95"] == nil {
		t.Fatal(first)
	}
	if last["missing_seconds"] != 1800.0 || last["p95"] != nil {
		t.Fatal("18 values are too few for a 95th percentile", last)
	}

	between.Set("limit", "7")
	total, pages := 0, 0
	for cursor := ""; ; pages++ {
		between.Set("cursor", cursor)
		out := get(t, s, base+"/measurements?"+between.Encode(), 200)
		for _, p := range out["points"].([]any) {
			total++
			if m := p.(map[string]any); m["median"] != 20.0 || m["min"] != 10.0 || m["interval_seconds"] != 300.0 {
				t.Fatal(m)
			}
		}
		if out["next_cursor"] == nil {
			break
		}
		cursor = out["next_cursor"].(string)
	}
	if total != 18 || pages != 2 {
		t.Fatal(total, pages)
	}

	between.Set("family", "")
	between.Del("cursor")
	between.Set("limit", "100")
	points = get(t, s, base+"/measurements?"+between.Encode(), 200)["points"].([]any)
	if len(points) != 18 || points[0].(map[string]any)["interval_seconds"] != nil {
		t.Fatal(len(points), points[0])
	}
}
