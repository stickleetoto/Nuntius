package agent

import (
	"context"
	"time"

	"nuntius/internal/hubapi"
)

// Settings apply when the agent starts without options, as a service does.
type Settings struct {
	IntervalSeconds int      `json:"interval_seconds"`
	Checks          []string `json:"checks"`
}

func (s Settings) Interval() time.Duration {
	if s.IntervalSeconds == 0 {
		return hubapi.DefaultInterval
	}
	return time.Duration(s.IntervalSeconds) * time.Second
}

// Settings returns the defaults when nothing was saved.
func (s *Store) Settings() (Settings, error) {
	settings := Settings{IntervalSeconds: int(hubapi.DefaultInterval / time.Second), Checks: []string{}}
	_, err := s.read("settings.json", &settings)
	return settings, err
}

func (s *Store) SaveSettings(ctx context.Context, settings Settings) error {
	release, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	return s.write("settings.json", settings)
}
