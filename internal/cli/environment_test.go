package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
)

type stubEnvironment struct{}

func (stubEnvironment) InspectEnvironment(_ context.Context, show bool) (model.EnvironmentReport, error) {
	w := &model.WiFi{}
	if show {
		w.SSID = "test\x1b[31m"
	}
	return model.EnvironmentReport{Links: []model.Link{{Name: "wlan0", WiFi: w, MTU: 1500}}}, nil
}

func TestEnvModes(t *testing.T) {
	var out bytes.Buffer
	a := App{out: &out, environment: service.EnvironmentService{Probe: stubEnvironment{}}}
	ctx := context.Background()
	if err := a.Run(ctx, []string{"env", "--json"}); err != nil || !json.Valid(out.Bytes()) || strings.Contains(out.String(), "ssid") {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := a.Run(ctx, []string{"env", "--show-wifi"}); err != nil || !strings.Contains(out.String(), "SSID") || strings.Contains(out.String(), "\x1b") {
		t.Fatal(out.String(), err)
	}
	if err := a.Run(ctx, []string{"env", "--show"}); err == nil {
		t.Fatal("accepted unknown option")
	}
}
