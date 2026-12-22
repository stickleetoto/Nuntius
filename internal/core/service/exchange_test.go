package service

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"nuntius/internal/core/model"
)

func encodedSample(t testing.TB, detail model.DetailLevel) ([]byte, model.Observation) {
	t.Helper()
	o := BuildObservation(NewID("node"), sampleState(), LinkFacts{Kinds: sampleKinds}, detail)
	data, err := EncodeObservation(o)
	if err != nil {
		t.Fatal(err)
	}
	return data, o
}

func TestObservationRoundTrip(t *testing.T) {
	for _, detail := range []model.DetailLevel{model.DetailBasic, model.DetailExtended} {
		data, want := encodedSample(t, detail)
		got, err := ReadObservation(bytes.NewReader(data))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%v\n%#v\n%#v", err, got, want)
		}
	}
}

// edit changes one value addressed by a JSON pointer. A nil value removes it.
func edit(t *testing.T, data []byte, pointer string, value any) []byte {
	t.Helper()
	var root any
	if err := json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(pointer[1:], "/")
	at := root
	for _, part := range parts[:len(parts)-1] {
		if list, ok := at.([]any); ok {
			at = list[part[0]-'0']
			continue
		}
		at = at.(map[string]any)[part]
	}
	object := at.(map[string]any)
	if last := parts[len(parts)-1]; value == nil {
		delete(object, last)
	} else {
		object[last] = value
	}
	out, _ := json.Marshal(root)
	return out
}

func TestDecodeNamesEveryMissingField(t *testing.T) {
	data, _ := encodedSample(t, model.DetailBasic)
	pointers := []string{"/node_id", "/observation_id", "/observed_at", "/tool_version", "/source/os", "/links/1/mtu", "/routes/ipv6/default", "/dns/status", "/missing"}
	for _, pointer := range pointers {
		data = edit(t, data, pointer, nil)
	}
	_, err := DecodeObservation(data)
	var problems *ExchangeError
	if !errors.As(err, &problems) || len(problems.Fields) != len(pointers) {
		t.Fatal(err)
	}
	for _, pointer := range pointers {
		if !strings.Contains(err.Error(), pointer+": required field is missing") {
			t.Errorf("no location for %s in %v", pointer, err)
		}
	}
}

func TestDecodeRejectsInvalidValues(t *testing.T) {
	data, _ := encodedSample(t, model.DetailExtended)
	for pointer, value := range map[string]any{
		"/format":                "other",
		"/schema_version":        2,
		"/node_id":               "node-../../escape",
		"/observation_id":        strings.Repeat("a", 36),
		"/observed_at":           "yesterday",
		"/detail":                "basic",
		"/source/os":             "linux\x1b[2J",
		"/links":                 map[string]any{},
		"/links/0/ref":           "wifi-1",
		"/links/0/mtu":           "1500",
		"/links/1/mtu":           -1,
		"/routes/ipv4/link":      "ethernet-9",
		"/routes/ipv4/default":   "maybe",
		"/dns/server_count":      0,
		"/dns/status":            "fine",
		"/extended/hostname":     "pc\u202egnp",
		"/extended/links/0/name": strings.Repeat("n", 300),
		"/extended/links/1/ref":  "../x",
	} {
		if _, err := DecodeObservation(edit(t, data, pointer, value)); err == nil {
			t.Errorf("accepted %s = %v", pointer, value)
		}
	}
}

func TestDecodeReportsPositionAndSize(t *testing.T) {
	_, err := DecodeObservation([]byte("{\n  \"format\": nope\n}"))
	if err == nil || !strings.Contains(err.Error(), "line 2, column 14") {
		t.Fatal(err)
	}
	if _, err := ReadObservation(strings.NewReader(strings.Repeat(" ", MaxObservationBytes+1))); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Fatal(err)
	}
	for _, text := range []string{"", "[]", "null", "{}", "{} {}"} {
		if _, err := DecodeObservation([]byte(text)); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}

func TestDecodeDropsUnknownFields(t *testing.T) {
	data, want := encodedSample(t, model.DetailBasic)
	got, err := DecodeObservation(edit(t, data, "/future_field", map[string]any{"mac": "00:11"}))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
}

func FuzzDecodeObservation(f *testing.F) {
	basic, _ := encodedSample(f, model.DetailBasic)
	extended, _ := encodedSample(f, model.DetailExtended)
	f.Add(basic)
	f.Add(extended)
	f.Fuzz(func(t *testing.T, data []byte) {
		o, err := DecodeObservation(data)
		if err != nil {
			return
		}
		again, err := EncodeObservation(o)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := DecodeObservation(again); err != nil {
			t.Fatalf("accepted input does not survive a round trip: %v", err)
		}
	})
}

// encoding/json matches keys without regard to case, so a variant would fill a
// field that the checks on the exact name never saw.
func TestDecodeRejectsKeysInAnotherCase(t *testing.T) {
	data, _ := encodedSample(t, model.DetailExtended)
	for _, pointer := range []string{
		"/FORMAT", "/LINKS", "/Extended", "/lin\u212as" /* Kelvin sign */, "/source/OS", "/links/1/Mtu", "/routes/IPv4", "/routes/ipv4/LINK",
		"/dns/server_Count", "/extended/DNS_servers", "/extended/links/1/Name",
	} {
		_, err := DecodeObservation(edit(t, data, pointer, 1))
		if err == nil || !strings.Contains(err.Error(), pointer+": must be spelled") {
			t.Errorf("%s: %v", pointer, err)
		}
	}
}

func TestDecodeLocatesWrongTypes(t *testing.T) {
	data, _ := encodedSample(t, model.DetailExtended)
	want := map[string]any{
		"/observed_at": "yesterday", "/links/2/mtu": "1500", "/links/0/mtu": 1.5, "/links/1/up": "yes", "/links/1/ref": 7, "/source/os": []any{},
		"/routes/ipv4/link": false, "/extended/hostname": 3, "/extended/links/1/name": 4, "/extended/links/1/addresses": "a",
	}
	for pointer, value := range want {
		data = edit(t, data, pointer, value)
	}
	_, err := DecodeObservation(data)
	var problems *ExchangeError
	if !errors.As(err, &problems) || len(problems.Fields) != len(want) {
		t.Fatal(err)
	}
	for _, f := range problems.Fields {
		if want[f.Pointer] == nil {
			t.Error(f)
		}
	}

	data, _ = encodedSample(t, model.DetailExtended)
	for pointer, value := range map[string]any{"/extended/dns_servers": []any{"a", "b\x1b"}, "/extended/links/1/addresses": []any{"a", 5}} {
		if _, err := DecodeObservation(edit(t, data, pointer, value)); err == nil || !strings.Contains(err.Error(), pointer+"/1:") {
			t.Error(pointer, err)
		}
	}
}

func TestDecodeLimitsReportedProblems(t *testing.T) {
	data, _ := encodedSample(t, model.DetailExtended)
	many := make([]any, 60000)
	for i := range many {
		many[i] = 1
	}
	_, err := DecodeObservation(edit(t, data, "/extended/dns_servers", many))
	if err == nil || len(err.Error()) > 16<<10 {
		t.Fatal(len(err.Error()))
	}
}

func TestObservedAtIsCheckedInUTC(t *testing.T) {
	data, _ := encodedSample(t, model.DetailBasic)
	for value, valid := range map[string]bool{
		"9999-12-31T23:59:59Z": true, "9999-12-31T23:59:59-01:00": false, "1970-01-01T00:00:00+01:00": false, "1969-12-31T23:30:00-01:00": true,
	} {
		if _, err := DecodeObservation(edit(t, data, "/observed_at", value)); (err == nil) != valid {
			t.Errorf("%s: %v", value, err)
		}
	}
}
