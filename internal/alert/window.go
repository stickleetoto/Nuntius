package alert

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"unicode"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
)

const maxNote = 500

func validNote(note string) error {
	runes := []rune(note)
	if len(runes) > maxNote || slices.ContainsFunc(runes, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return fmt.Errorf("note must be one line of at most %d characters", maxNote)
	}
	return nil
}

// Windows returns the maintenance windows, including ended ones.
func (m *Manager) Windows(ctx context.Context) ([]Window, error) {
	release, err := m.open(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return slices.Clone(m.state.Windows), nil
}

func (m *Manager) AddWindow(ctx context.Context, w Window) error {
	w.Start, w.End, w.Ended = w.Start.UTC(), w.End.UTC(), false
	switch {
	case !rulePattern.MatchString(w.Name):
		return errors.New("name needs 1 to 64 lowercase letters, digits, - or _")
	case len(w.Devices) == 0 || slices.Contains(w.Devices, ""):
		return fmt.Errorf("name at least one device, or %q for all", Any)
	case !w.End.After(w.Start) || w.End.Sub(w.Start) > 30*24*time.Hour:
		return errors.New("a window must end after its start and last at most 30 days")
	case !w.End.After(m.now()):
		return errors.New("this window is already over")
	}
	if err := validNote(w.Note); err != nil {
		return err
	}
	return m.changeWindows(ctx, func(windows []Window) ([]Window, error) {
		if slices.ContainsFunc(windows, func(old Window) bool { return old.Name == w.Name && !old.Ended }) {
			return nil, fmt.Errorf("window %q already exists", w.Name)
		}
		windows = slices.DeleteFunc(windows, func(old Window) bool { return old.Name == w.Name })
		if len(windows) >= maxWindows {
			i := slices.IndexFunc(windows, func(old Window) bool { return old.Ended })
			if i < 0 {
				return nil, fmt.Errorf("at most %d windows", maxWindows)
			}
			windows = slices.Delete(windows, i, i+1)
		}
		return append(windows, w), nil
	})
}

// EndWindow ends a window now. One that has not started is removed.
func (m *Manager) EndWindow(ctx context.Context, name string) error {
	return m.changeWindows(ctx, func(windows []Window) ([]Window, error) {
		i := slices.IndexFunc(windows, func(w Window) bool { return w.Name == name && !w.Ended })
		if i < 0 {
			return nil, fmt.Errorf("no current window is named %q", name)
		}
		if now := m.now(); now.After(windows[i].Start) {
			windows[i].End = now
			return windows, nil
		}
		return slices.Delete(windows, i, i+1), nil
	})
}

func (m *Manager) changeWindows(ctx context.Context, edit func([]Window) ([]Window, error)) error {
	release, err := m.open(ctx)
	if err != nil {
		return err
	}
	defer release()
	windows, err := edit(slices.Clone(m.state.Windows))
	if err != nil {
		return err
	}
	m.state.Windows = windows
	return m.save()
}

// endWindows sums up, once per window, what its silence may have hidden.
func (m *Manager) endWindows(devices []Device, now time.Time) (events []model.AlertEvent) {
	for i := range m.state.Windows {
		w := &m.state.Windows[i]
		if w.Ended || now.Before(w.End) {
			continue
		}
		w.Ended = true
		open := m.openIncidents(func(id string) bool {
			return slices.ContainsFunc(devices, func(d Device) bool { return d.ID == id && Rule{Devices: w.Devices}.covers(d) })
		})
		// Also without open incidents, so that the state is saved.
		events = append(events, model.AlertEvent{ID: service.NewID("evt"), Type: model.EventWindowEnded, At: w.End, Window: w.Name, Open: open})
	}
	return events
}
