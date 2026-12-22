package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"nuntius/internal/core/model"
)

type fakeEnvironment struct{}

func (fakeEnvironment) InspectEnvironment(context.Context, bool) (model.EnvironmentReport, error) {
	return model.EnvironmentReport{Links: []model.Link{
		{Name: "Wi-Fi", WiFi: &model.WiFi{SSID: "private", BSSID: "secret", Signal: "70%"}},
		{Name: "Tailscale"}, {Name: "utun3"}, {Name: "tunnelstudio"}, {Name: "wg0"},
	}}, nil
}

func TestEnvironmentPrivacyAndHints(t *testing.T) {
	s := EnvironmentService{Probe: fakeEnvironment{}}
	r, err := s.Inspect(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(r)
	if strings.Contains(string(data), "private") || strings.Contains(string(data), "secret") || r.Links[0].WiFi.Signal != "70%" || len(r.Warnings) == 0 {
		t.Fatal(string(data))
	}
	for i, want := range []string{"", "tailscale", "utun", "", "wg"} {
		if r.Links[i].VPNHint != want {
			t.Fatal(r.Links[i])
		}
	}
	r, err = s.Inspect(context.Background(), true)
	if err != nil || r.Links[0].WiFi.SSID != "private" {
		t.Fatal(r, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = s.Inspect(ctx, false); err != context.Canceled {
		t.Fatal(err)
	}
}
