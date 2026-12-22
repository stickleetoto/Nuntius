package devdata

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/hub"
	"nuntius/internal/web"
)

func start(tb testing.TB, devices, days int) (*Data, string) {
	tb.Helper()
	data := Open(tb.TempDir(), devices, days, time.Now())
	ctx, cancel := context.WithCancel(context.Background())
	if err := data.Fill(ctx); err != nil {
		tb.Fatal(err)
	}
	server, err := web.New(web.Options{Listen: "127.0.0.1:0", Devices: web.HubDevices{Store: data.Hub}, History: web.NewHubHistory(data.History), Incidents: data.Incidents()})
	if err != nil {
		tb.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx) }()
	tb.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			tb.Error(err)
		}
	})
	return data, "http://" + server.Addr().String()
}

func read(tb testing.TB, url string, into any) {
	tb.Helper()
	response, err := http.Get(url)
	if err != nil {
		tb.Fatal(err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusOK {
		tb.Fatalf("%s: %d %s", url, response.StatusCode, body)
	}
	if err := json.Unmarshal(body, into); err != nil {
		tb.Fatal(err)
	}
}

// The integration scenario of v1.3: one silent device and one latency incident
// can be told apart, and the page agrees with nuntius hub nodes.
func TestDashboardAgreesWithCommand(t *testing.T) {
	data, base := start(t, 14, 3)
	var page struct {
		Devices []struct {
			ID         string              `json:"device_id"`
			Connection model.HubConnection `json:"connection"`
		} `json:"devices"`
	}
	read(t, base+"/api/v1/devices", &page)
	command, err := hub.Status(context.Background(), data.Hub, time.Now())
	if err != nil || len(command) != 14 || len(page.Devices) != 14 {
		t.Fatal(len(command), len(page.Devices), err)
	}
	count := map[model.HubConnection]int{}
	for i, n := range command {
		if page.Devices[i].ID != n.ID || page.Devices[i].Connection != n.Connection {
			t.Errorf("%s: %v, command says %s", n.Alias, page.Devices[i], n.Connection)
		}
		count[n.Connection]++
	}
	if count[model.ConnectionMissing] != 1 || count[model.ConnectionDelayed] != 1 || count[model.ConnectionNever] != 1 || count[model.ConnectionRevoked] != 1 || count[model.ConnectionUncertain] != 1 {
		t.Fatal(count)
	}

	var incidents struct {
		Incidents []web.Incident `json:"incidents"`
	}
	read(t, base+"/api/v1/incidents?state=ongoing&device="+ID(Slow), &incidents)
	if len(incidents.Incidents) != 1 {
		t.Fatal(incidents)
	}
	i := incidents.Incidents[0]
	var graph struct {
		Points []struct {
			At     time.Time `json:"at"`
			Median *float64  `json:"median"`
		} `json:"points"`
	}
	read(t, base+"/api/v1/devices/"+i.DeviceID+"/measurements?family=ipv4&metric=echo_rtt&unit=ms&target="+i.Target+
		"&from="+i.OpenedAt.Add(-time.Hour).Format(time.RFC3339)+"&to="+i.LastSeenAt.Format(time.RFC3339), &graph)
	before, during := 0.0, 0.0
	for _, p := range graph.Points {
		if p.At.Before(i.OpenedAt.Add(-15 * time.Minute)) {
			before = max(before, *p.Median)
		} else if p.At.After(i.OpenedAt) {
			during = max(during, *p.Median)
		}
	}
	if before == 0 || during < 3*before {
		t.Fatalf("the incident is not visible: %.1f before, %.1f during", before, during)
	}
}
