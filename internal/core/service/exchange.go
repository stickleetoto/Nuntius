package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"nuntius/internal/core/model"
	"nuntius/internal/core/port"
)

const (
	MaxObservationBytes = 256 << 10
	maxObservedItems    = 256 // per list
	maxObservedText     = 256 // bytes
	maxObservedServers  = 1000
	// Clocks without time synchronization, as on a Raspberry Pi, drift by minutes.
	maxClockLead = 10 * time.Minute
)

// EncodeObservation returns the exchange file contents. It reads them back, so
// no writer can produce a file that DecodeObservation refuses.
func EncodeObservation(o model.Observation) ([]byte, error) {
	data, err := marshalObservation(o)
	if err != nil {
		return nil, err
	}
	if _, err := DecodeObservation(data); err != nil {
		return nil, fmt.Errorf("no device could import this observation: %w", err)
	}
	return data, nil
}

func marshalObservation(o model.Observation) ([]byte, error) {
	data, err := json.MarshalIndent(o, "", "  ")
	return append(data, '\n'), err
}

// FieldError points at one problem using a JSON pointer such as /links/0/mtu.
type FieldError struct{ Pointer, Problem string }

const maxProblems = 100

// ExchangeError lists the problems found in an exchange file, up to maxProblems.
type ExchangeError struct{ Fields []FieldError }

func (e *ExchangeError) Error() string {
	parts := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		parts[i] = f.Pointer + ": " + f.Problem
	}
	return "invalid observation: " + strings.Join(parts, "; ")
}

func (e *ExchangeError) add(pointer, problem string) {
	found := FieldError{pointer, problem}
	if len(e.Fields) < maxProblems && !slices.Contains(e.Fields, found) {
		e.Fields = append(e.Fields, found)
	}
}

// ReadObservation stops reading as soon as the size limit is exceeded.
func ReadObservation(r io.Reader) (model.Observation, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxObservationBytes+1))
	if err != nil {
		return model.Observation{}, err
	}
	return DecodeObservation(data)
}

// DecodeObservation validates untrusted input. Unknown fields are dropped so a
// newer device can still report to an older reader.
func DecodeObservation(data []byte) (model.Observation, error) {
	if len(data) > MaxObservationBytes {
		return model.Observation{}, fmt.Errorf("observation is larger than %d KiB", MaxObservationBytes>>10)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			line, column := position(data, syntax.Offset)
			return model.Observation{}, fmt.Errorf("not valid JSON at line %d, column %d: %w", line, column, err)
		}
		return model.Observation{}, errors.New("not a JSON object")
	}
	if raw["format"] != model.ObservationFormat {
		return model.Observation{}, &ExchangeError{Fields: []FieldError{{"/format", fmt.Sprintf("must be %q", model.ObservationFormat)}}}
	}
	if v, ok := raw["schema_version"].(float64); !ok || v != model.ObservationVersion {
		return model.Observation{}, &ExchangeError{Fields: []FieldError{{"/schema_version", fmt.Sprintf("this Nuntius reads version %d only", model.ObservationVersion)}}}
	}
	// The second pass keeps number text, because 1.0 and 1e3 are not integers here.
	numbers := json.NewDecoder(bytes.NewReader(data))
	numbers.UseNumber()
	if err := numbers.Decode(&raw); err != nil {
		return model.Observation{}, err
	}
	problems := &ExchangeError{}
	checkTypes(raw, reflect.TypeFor[model.Observation](), "", problems)
	requireFields(raw, "", observationFields, problems)
	if len(problems.Fields) > 0 {
		return model.Observation{}, problems
	}
	var o model.Observation
	if err := json.Unmarshal(data, &o); err != nil {
		return model.Observation{}, fmt.Errorf("invalid observation: %w", err)
	}
	o.ObservedAt = o.ObservedAt.UTC()
	validateObservation(&o, problems)
	if len(problems.Fields) > 0 {
		return model.Observation{}, problems
	}
	return o, nil
}

var tooManyItems = fmt.Sprintf("has more than %d entries", maxObservedItems)

// checkTypes compares parsed JSON with the Go type it will be decoded into.
// encoding/json reports wrong types without a list index and accepts keys in any
// case, which would fill a field that the exact-name checks never saw.
func checkTypes(value any, want reflect.Type, pointer string, problems *ExchangeError) {
	if value == nil {
		return
	}
	if want.Kind() == reflect.Pointer {
		want = want.Elem()
	}
	ok, expected := true, ""
	switch {
	case want == reflect.TypeFor[time.Time]():
		var text string
		text, ok = value.(string)
		ok = ok && new(time.Time).UnmarshalText([]byte(text)) == nil
		expected = "an RFC 3339 time"
	case want.Kind() == reflect.Struct:
		var object map[string]any
		object, ok = value.(map[string]any)
		expected = "an object"
		for _, key := range sortedKeys(object) {
			for i := range want.NumField() {
				field := want.Field(i)
				name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
				if key == name {
					checkTypes(object[key], field.Type, pointer+"/"+key, problems)
				} else if strings.EqualFold(key, name) {
					problems.add(pointer+"/"+key, fmt.Sprintf("must be spelled %q", name))
				}
			}
		}
	case want.Kind() == reflect.Slice:
		var items []any
		items, ok = value.([]any)
		expected = "an array"
		if len(items) > maxObservedItems {
			problems.add(pointer, tooManyItems)
			return
		}
		for i, item := range items {
			checkTypes(item, want.Elem(), fmt.Sprintf("%s/%d", pointer, i), problems)
		}
	case want.Kind() == reflect.Int:
		var number json.Number
		number, ok = value.(json.Number)
		if ok {
			_, err := strconv.Atoi(number.String())
			ok = err == nil
		}
		expected = "an integer"
	case want.Kind() == reflect.Bool:
		_, ok = value.(bool)
		expected = "true or false"
	default:
		_, ok = value.(string)
		expected = "a string"
	}
	if !ok {
		problems.add(pointer, "must be "+expected)
	}
}

// A required field is a nested set of fields, a list with required item
// fields, or a leaf.
type fieldSet map[string]any
type listOf fieldSet

var observationFields = fieldSet{
	"observation_id": nil, "node_id": nil, "observed_at": nil, "tool_version": nil, "detail": nil,
	"source":  fieldSet{"os": nil, "arch": nil},
	"links":   listOf{"ref": nil, "kind": nil, "up": nil, "mtu": nil},
	"routes":  fieldSet{"ipv4": fieldSet{"default": nil}, "ipv6": fieldSet{"default": nil}},
	"dns":     fieldSet{"status": nil, "server_count": nil},
	"missing": listOf{"field": nil, "reason": nil},
}

func requireFields(value any, pointer string, fields fieldSet, problems *ExchangeError) {
	object, ok := value.(map[string]any)
	if !ok {
		problems.add(pointer, "must be an object")
		return
	}
	for _, name := range sortedKeys(fields) {
		at := pointer + "/" + name
		child, ok := object[name]
		if !ok || child == nil {
			problems.add(at, "required field is missing")
			continue
		}
		switch want := fields[name].(type) {
		case fieldSet:
			requireFields(child, at, want, problems)
		case listOf:
			items, ok := child.([]any)
			if !ok {
				problems.add(at, "must be an array")
				continue
			}
			if len(items) > maxObservedItems {
				continue // reported by checkTypes
			}
			for i, item := range items {
				requireFields(item, fmt.Sprintf("%s/%d", at, i), fieldSet(want), problems)
			}
		}
	}
}

var (
	refPattern   = regexp.MustCompile(`^(ethernet|wifi|tunnel|loopback|virtual|other)-[1-9][0-9]{0,3}$`)
	fieldPattern = regexp.MustCompile(`^[a-z][a-z0-9_.]{0,63}$`)
	tokenPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
)

func validateObservation(o *model.Observation, problems *ExchangeError) {
	check := func(ok bool, pointer, problem string) {
		if !ok {
			problems.add(pointer, problem)
		}
	}
	check(ValidID(ObservationIDPrefix, o.ID), "/observation_id", "is not a valid ID")
	check(ValidID(NodeIDPrefix, o.NodeID), "/node_id", "is not a valid ID")
	check(o.ObservedAt.Year() >= 1970 && o.ObservedAt.Year() <= 9999, "/observed_at", "is out of range")
	check(tokenPattern.MatchString(o.ToolVersion), "/tool_version", "is not a version")
	check(tokenPattern.MatchString(o.Source.OS), "/source/os", "is not a platform name")
	check(tokenPattern.MatchString(o.Source.Arch), "/source/arch", "is not an architecture name")
	check(o.Detail == model.DetailBasic || o.Detail == model.DetailExtended, "/detail", "must be basic or extended")
	check(o.Detail == model.DetailExtended || o.Extended == nil, "/extended", "is only allowed with extended detail")

	refs := map[string]bool{}
	for i, link := range o.Links {
		at := fmt.Sprintf("/links/%d", i)
		check(refPattern.MatchString(link.Ref) && strings.HasPrefix(link.Ref, string(link.Kind)+"-"), at+"/ref", "does not match its kind")
		check(!refs[link.Ref], at+"/ref", "is repeated")
		check(link.MTU >= 0 && int64(link.MTU) <= 1<<32-1, at+"/mtu", "is out of range")
		refs[link.Ref] = true
	}
	for i, route := range []model.DefaultRoute{o.Routes.IPv4, o.Routes.IPv6} {
		at := []string{"/routes/ipv4", "/routes/ipv6"}[i]
		check(route.Default == model.Present || route.Default == model.Absent || route.Default == model.PresenceUnknown, at+"/default", "must be present, absent or unknown")
		check(route.LinkRef == "" || route.Default == model.Present && refs[route.LinkRef], at+"/link", "does not name a listed link")
	}
	switch o.DNS.Status {
	case model.DNSConfigured:
		check(o.DNS.ServerCount > 0 && o.DNS.ServerCount <= maxObservedServers, "/dns/server_count", "is out of range")
	case model.DNSNone, model.DNSUnknown:
		check(o.DNS.ServerCount == 0, "/dns/server_count", "must be 0 without configured servers")
	default:
		check(false, "/dns/status", "must be configured, none or unknown")
	}
	for i, missing := range o.Missing {
		at := fmt.Sprintf("/missing/%d", i)
		check(fieldPattern.MatchString(missing.Field), at+"/field", "is not a field name")
		check(fieldPattern.MatchString(string(missing.Reason)), at+"/reason", "is not a reason code")
	}
	if o.Extended != nil {
		validateExtended(o.Extended, check)
	}
}

func validateExtended(e *model.ExtendedDetail, check func(bool, string, string)) {
	text := func(pointer, value string) {
		check(plainText(value), pointer, "contains control characters or is too long")
	}
	list := func(pointer string, values []string) {
		for i, value := range values {
			text(fmt.Sprintf("%s/%d", pointer, i), value)
		}
	}
	text("/extended/hostname", e.Hostname)
	list("/extended/default_gateways", e.Gateways)
	list("/extended/dns_servers", e.DNSServers)
	for i, link := range e.Links {
		at := fmt.Sprintf("/extended/links/%d", i)
		check(refPattern.MatchString(link.Ref), at+"/ref", "is not a link reference")
		text(at+"/name", link.Name)
		list(at+"/addresses", link.Addresses)
	}
}

// plainText refuses escape sequences that could rewrite a reader's terminal.
func plainText(value string) bool {
	if !utf8.ValidString(value) || len(value) > maxObservedText {
		return false
	}
	return !strings.ContainsFunc(value, notPlain)
}

func notPlain(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

// toPlainText returns the closest text that plainText accepts.
func toPlainText(value string) string {
	value = strings.Map(func(r rune) rune {
		if notPlain(r) {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(value, "?"))
	if len(value) > maxObservedText {
		cut := maxObservedText
		for !utf8.RuneStart(value[cut]) {
			cut--
		}
		value = value[:cut]
	}
	return value
}

func position(data []byte, offset int64) (line, column int) {
	if offset > int64(len(data)) {
		offset = int64(len(data))
	}
	before := data[:max(offset-1, 0)]
	return bytes.Count(before, []byte("\n")) + 1, len(before) - bytes.LastIndexByte(before, '\n')
}

// ImportService stores observations that arrived as files.
type ImportService struct {
	Nodes        NodeService
	Observations port.ObservationStorage
}

type ImportResult struct {
	NodeID        string    `json:"node_id"`
	Alias         string    `json:"alias"`
	ObservationID string    `json:"observation_id"`
	ObservedAt    time.Time `json:"observed_at"`
	// Duplicate means the same observation was already stored.
	Duplicate bool `json:"duplicate"`
	// Registered means this import added the device to the registry.
	Registered bool `json:"registered"`
	// Removed counts older observations that retention deleted for this one.
	Removed int `json:"removed_old,omitempty"`
	// AheadSeconds is set when the observation is dated clearly after now.
	AheadSeconds int64 `json:"ahead_seconds,omitempty"`
}

// Import registers an unknown device under alias, or under a name derived from
// its ID when alias is empty. An alias never renames a registered device.
func (s ImportService) Import(ctx context.Context, o model.Observation, alias string) (ImportResult, error) {
	result := ImportResult{NodeID: o.NodeID, ObservationID: o.ID, ObservedAt: o.ObservedAt}
	node, err := s.Nodes.Resolve(ctx, o.NodeID)
	switch {
	case errors.Is(err, port.ErrNotFound):
		if alias == "" {
			alias = "device-" + ShortID(o.NodeID)
		}
		node, result.Registered, err = s.Nodes.getOrAdd(ctx, model.Node{ID: o.NodeID, Alias: alias, OS: o.Source.OS, Arch: o.Source.Arch})
		if err != nil {
			return result, err
		}
	case err != nil:
		return result, err
	case node.OS == "" && node.Arch == "":
		// Registered by ID only, before its first observation.
		if node, err = s.Nodes.setPlatform(ctx, node.ID, o.Source); err != nil {
			return result, err
		}
	}
	result.Alias = node.Alias
	added, removed, err := s.Observations.SaveObservation(ctx, o)
	result.Removed = removed
	if ahead := o.ObservedAt.Sub(s.Nodes.now()); err == nil && ahead > maxClockLead {
		result.AheadSeconds = int64(ahead / time.Second)
	}
	result.Duplicate = err == nil && !added
	return result, err
}
