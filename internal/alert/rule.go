// Package alert decides from measurements when a problem starts and ends.
package alert

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"nuntius/internal/core/model"
)

const (
	rulesVersion = 1
	maxRules     = 200
	maxCount     = 1000
	maxDuration  = 7 * 24 * time.Hour

	// Any matches every device or target. It must be written out, so that an
	// empty list cannot select everything by mistake.
	Any = "*"
)

// Statistic turns one measurement into the number a rule compares.
type Statistic string

const (
	Loss   Statistic = "loss"
	Median Statistic = "median"
	Max    Statistic = "max"
	Min    Statistic = "min"
)

var rulePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Duration is written as "10m" in rule files.
type Duration time.Duration

func (d Duration) MarshalText() ([]byte, error) { return []byte(time.Duration(d).String()), nil }

func (d *Duration) UnmarshalText(text []byte) error {
	v, err := time.ParseDuration(string(text))
	*d = Duration(v)
	return err
}

// Rule opens an incident when one of its three conditions is met: Consecutive
// bad measurements, only bad measurements For a time, or Count bad ones Within
// a time.
type Rule struct {
	Name     string   `json:"name"`
	Severity string   `json:"severity"`
	Devices  []string `json:"devices"`
	Targets  []string `json:"targets"`
	// Family limits the rule to ipv4 or ipv6. Otherwise each is judged alone.
	Family    string    `json:"family,omitempty"`
	Metric    string    `json:"metric"`
	Statistic Statistic `json:"statistic"`
	Unit      string    `json:"unit"`

	Above *float64 `json:"above,omitempty"`
	Below *float64 `json:"below,omitempty"`
	// Recover is the value that counts as good again. Between it and the limit
	// nothing changes.
	Recover *float64 `json:"recover"`

	Consecutive int      `json:"consecutive,omitempty"`
	For         Duration `json:"for,omitempty"`
	Count       int      `json:"count,omitempty"`
	Within      Duration `json:"within,omitempty"`
	// RecoverAfter is the number of good measurements in a row that end an
	// incident.
	RecoverAfter int `json:"recover_after"`
}

type ruleFile struct {
	Version int    `json:"schema_version"`
	Rules   []Rule `json:"rules"`
}

// ParseRules reads a rule file. Units maps each known metric to its unit. All
// problems are reported together, and one of them rejects the file.
func ParseRules(data []byte, units map[string]string) ([]Rule, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var file ruleFile
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("rule file: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("rule file: unexpected text after the end")
	}
	if file.Version != rulesVersion {
		return nil, fmt.Errorf("rule file: schema_version must be %d", rulesVersion)
	}
	if len(file.Rules) > maxRules {
		return nil, fmt.Errorf("rule file: at most %d rules", maxRules)
	}
	var errs []error
	names := map[string]bool{}
	for i, r := range file.Rules {
		if names[r.Name] {
			errs = append(errs, fmt.Errorf("rule %d: name %q is used twice", i+1, r.Name))
		}
		names[r.Name] = true
		for _, problem := range r.problems(units) {
			errs = append(errs, fmt.Errorf("rule %d (%s): %s", i+1, r.Name, problem))
		}
	}
	return file.Rules, errors.Join(errs...)
}

func (r Rule) problems(units map[string]string) (out []string) {
	check := func(ok bool, format string, args ...any) {
		if !ok {
			out = append(out, fmt.Sprintf(format, args...))
		}
	}
	check(rulePattern.MatchString(r.Name), "name needs 1 to 64 lowercase letters, digits, - or _")
	check(r.Severity == "warning" || r.Severity == "critical", "severity must be warning or critical")
	for field, list := range map[string][]string{"devices": r.Devices, "targets": r.Targets} {
		blank := slices.ContainsFunc(list, func(s string) bool { return strings.TrimSpace(s) == "" })
		check(len(list) > 0 && !blank, "%s must name at least one, or %q for all", field, Any)
	}
	check(r.Family == "" || r.Family == "ipv4" || r.Family == "ipv6", "family must be ipv4 or ipv6")

	unit, known := units[r.Metric]
	check(known, "metric %q is unknown", r.Metric)
	switch r.Statistic {
	case Loss:
		check(r.Unit == "%", "unit of loss must be %%")
	case Median, Max, Min:
		check(!known || r.Unit == unit, "unit of %s must be %s", r.Metric, unit)
	default:
		check(false, "statistic must be loss, median, max or min")
	}

	limit := r.Above
	if limit == nil {
		limit = r.Below
	}
	check((r.Above == nil) != (r.Below == nil), "needs either above or below")
	check(r.Recover != nil, "needs recover, the value that counts as good again")
	for _, v := range []*float64{limit, r.Recover} {
		if v != nil {
			check(*v >= 0 && !math.IsInf(*v, 0), "values must not be negative")
			check(r.Statistic != Loss || *v <= 100, "loss cannot exceed 100 %%")
		}
	}
	if r.Recover != nil && (r.Above == nil) != (r.Below == nil) {
		check(r.Above == nil || *r.Recover <= *r.Above, "recover must not be greater than above")
		check(r.Below == nil || *r.Recover >= *r.Below, "recover must not be less than below")
	}
	check(r.Above == nil || r.Statistic != Loss || *r.Above < 100, "loss is never above 100 %%")

	conditions := 0
	for _, used := range []bool{r.Consecutive != 0, r.For != 0, r.Count != 0 || r.Within != 0} {
		if used {
			conditions++
		}
	}
	check(conditions == 1, "needs exactly one of consecutive, for, or count with within")
	check(r.Consecutive >= 0 && r.Consecutive <= maxCount && r.Count >= 0 && r.Count <= maxCount, "counts must be 1 to %d", maxCount)
	check((r.Count > 0) == (r.Within > 0), "count and within belong together")
	check(r.For >= 0 && r.Within >= 0 && r.For <= Duration(maxDuration) && r.Within <= Duration(maxDuration), "durations must be between 0 and 7 days")
	check(r.RecoverAfter >= 1 && r.RecoverAfter <= maxCount, "recover_after must be 1 to %d", maxCount)
	return out
}

func (r Rule) matches(device Device, s model.Series) bool {
	return s.Metric == r.Metric && (r.Family == "" || r.Family == s.Family) &&
		(slices.Contains(r.Targets, Any) || slices.Contains(r.Targets, s.Target)) && r.covers(device)
}

func (r Rule) covers(device Device) bool {
	return slices.Contains(r.Devices, Any) || slices.Contains(r.Devices, device.ID) || device.Alias != "" && slices.Contains(r.Devices, device.Alias)
}

type verdict int

const (
	// neither is a value between the limits, or no value at all.
	neither verdict = iota
	good
	bad
)

func (r Rule) judge(m model.Measurement) (float64, verdict) {
	value, ok := r.value(m)
	switch {
	case !ok:
		return 0, neither
	case r.Above != nil && value > *r.Above, r.Below != nil && value < *r.Below:
		return value, bad
	case r.Above != nil && value <= *r.Recover, r.Below != nil && value >= *r.Recover:
		return value, good
	}
	return value, neither
}

func (r Rule) value(m model.Measurement) (float64, bool) {
	if r.Statistic == Loss {
		return 100 * float64(m.Attempts-len(m.Values)) / float64(m.Attempts), m.Attempts > 0
	}
	if len(m.Values) == 0 {
		return 0, false // a complete failure has no latency
	}
	values := slices.Sorted(slices.Values(m.Values))
	switch r.Statistic {
	case Max:
		return values[len(values)-1], true
	case Min:
		return values[0], true
	}
	middle := len(values) / 2
	if len(values)%2 == 0 {
		return (values[middle-1] + values[middle]) / 2, true
	}
	return values[middle], true
}
