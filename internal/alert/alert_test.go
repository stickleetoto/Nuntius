package alert

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

var (
	start  = time.Date(2026, 5, 4, 10, 0, 0, 0, time.UTC)
	node   = "node-" + strings.Repeat("a", 32)
	device = Device{ID: node, Alias: "pi"}
	units  = map[string]string{"echo_rtt": "ms"}
)

func ptr(v float64) *float64 { return &v }

func lossRule() Rule {
	return Rule{Name: "gateway-loss", Severity: "critical", Devices: []string{"pi"}, Targets: []string{"gateway"}, Metric: "echo_rtt",
		Statistic: Loss, Unit: "%", Above: ptr(40), Recover: ptr(10), Consecutive: 3, RecoverAfter: 2}
}

// replay turns each character into one measurement per minute: a digit is the
// loss in tens of percent, x is complete loss and . a missing measurement.
func replay(rule Rule, pattern string) []model.AlertEvent {
	var all []model.Measurement
	for i, c := range pattern {
		if c == '.' {
			continue
		}
		lost := 10
		if c != 'x' {
			lost = int(c - '0')
		}
		all = append(all, model.Measurement{ID: fmt.Sprintf("msr-%032x", i), Series: model.Series{NodeID: node, Target: "gateway", Family: "ipv4", Metric: "echo_rtt", Unit: "ms"},
			At: start.Add(time.Duration(i) * time.Minute), IntervalSeconds: 60, Attempts: 10, Values: slices.Repeat([]float64{5}, 10-lost)})
	}
	return Simulate([]Rule{rule}, []Device{device}, all, start.Add(time.Duration(len(pattern))*time.Minute))
}

func summary(events []model.AlertEvent) string {
	var out []string
	for _, e := range events {
		out = append(out, fmt.Sprintf("%s@%d", e.Type, int(e.At.Sub(start).Minutes())))
	}
	return strings.Join(out, " ")
}

func TestConditions(t *testing.T) {
	duration := lossRule()
	duration.Consecutive, duration.For = 0, Duration(5*time.Minute)
	window := lossRule()
	window.Consecutive, window.Count, window.Within = 0, 3, Duration(10*time.Minute)
	latency := lossRule()
	latency.Statistic, latency.Unit, latency.Above, latency.Recover = Max, "ms", ptr(4), ptr(3)

	for _, test := range []struct {
		name    string
		rule    Rule
		pattern string
		want    string
	}{
		{"two failures and a success", lossRule(), "00xx00xx00", ""},
		{"three in a row", lossRule(), "00xxxxx00", "opened@4 closed@8"},
		{"one good value is not a recovery", lossRule(), "xxx0xxx0xxx", "opened@2"},
		{"values around the limit", lossRule(), "xxx3535353535", "opened@2"},
		{"between the limits interrupts a recovery", lossRule(), "xxx0202", "opened@2"},
		{"exactly at the limits", lossRule(), "444444xxx11", "opened@8 closed@10"},
		{"silence is not a recovery", lossRule(), "xxx......", "opened@2 no_data@3"},
		{"good before and after silence is not in a row", lossRule(), "xxx0.....0", "opened@2 no_data@4 data_resumed@9"},
		{"bad before and after silence is not in a row", lossRule(), "xx.....xx0", "no_data@2 data_resumed@7"},
		{"two missing measurements are tolerated", lossRule(), "xx..x", "opened@4"},
		{"whole scenario", lossRule(), "000x000xxxxxxx.......xx00000", "opened@9 no_data@14 data_resumed@21 closed@24"},
		{"not long enough", duration, "xxxxx0", ""},
		{"long enough", duration, "xxxxxx00", "opened@5 closed@7"},
		{"intermittent loss", window, "x000x000x", "opened@8"},
		{"rare loss", window, "x000000x000000x", ""},
		{"intermittent loss must stay away", window, "x00x00x000x00000000000", "opened@6 closed@20"},
		{"no latency during an outage", latency, "000xxx00", "opened@2"},
	} {
		if got := summary(replay(test.rule, test.pattern)); got != test.want {
			t.Errorf("%s: %s\n got %s\nwant %s", test.name, test.pattern, got, test.want)
		}
	}
}

func TestIncidentDescribesTheWholeProblem(t *testing.T) {
	events := replay(lossRule(), "05x7500")
	if len(events) != 2 {
		t.Fatal(summary(events))
	}
	i := events[1].Incident
	if i.ID != events[0].Incident.ID || !i.OpenedAt.Equal(start.Add(time.Minute)) || !i.DetectedAt.Equal(start.Add(3*time.Minute)) ||
		!i.LastBadAt.Equal(start.Add(4*time.Minute)) || i.Bad != 4 || i.Worst != 100 || i.Last != 50 || i.CloseReason != model.CloseRecovered {
		t.Fatalf("%+v", i)
	}
	window := lossRule()
	window.Consecutive, window.Count, window.Within = 0, 3, Duration(10*time.Minute)
	if i := replay(window, "0x0050060")[0].Incident; i.Worst != 100 || i.Bad != 3 || !i.OpenedAt.Equal(start.Add(time.Minute)) {
		t.Fatalf("%+v", i)
	}
	if opened := events[0].Incident; opened.ClosedAt != nil || opened.Bad != 3 {
		t.Fatalf("a later change altered the first event: %+v", opened)
	}
}

func TestRulesAreCheckedBeforeUse(t *testing.T) {
	encode := func(edit func(*Rule)) []byte {
		r := lossRule()
		edit(&r)
		data, err := json.Marshal(ruleFile{Version: 1, Rules: []Rule{r}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	rules, err := ParseRules(encode(func(*Rule) {}), units)
	if err != nil || len(rules) != 1 {
		t.Fatal(err)
	}
	for want, edit := range map[string]func(*Rule){
		"unit of loss":       func(r *Rule) { r.Unit = "ms" },
		"unit of echo_rtt":   func(r *Rule) { r.Statistic, r.Unit = Median, "s" },
		"targets must name":  func(r *Rule) { r.Targets = nil },
		"devices must name":  func(r *Rule) { r.Devices = []string{" "} },
		"is unknown":         func(r *Rule) { r.Metric = "speed" },
		"either above":       func(r *Rule) { r.Below = ptr(1) },
		"greater than above": func(r *Rule) { r.Recover = ptr(50) },
		"needs recover":      func(r *Rule) { r.Recover = nil },
		"never above 100":    func(r *Rule) { r.Above = ptr(100) },
		"exactly one":        func(r *Rule) { r.For = Duration(time.Minute) },
		"belong together":    func(r *Rule) { r.Consecutive, r.Count = 0, 3 },
		"durations":          func(r *Rule) { r.Consecutive, r.For = 0, Duration(-time.Minute) },
		"recover_after":      func(r *Rule) { r.RecoverAfter = 0 },
		"severity":           func(r *Rule) { r.Severity = "" },
		"name needs":         func(r *Rule) { r.Name = "A b" },
	} {
		if _, err := ParseRules(encode(edit), units); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	for _, text := range []string{"", "{}", `{"schema_version":1,"rules":[],"extra":1}`, `{"schema_version":1,"rules":[]} {}`} {
		if _, err := ParseRules([]byte(text), units); err == nil {
			t.Errorf("%q accepted", text)
		}
	}
}
