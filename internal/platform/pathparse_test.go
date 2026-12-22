package platform

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"nuntius/internal/core/model"
)

func fixture(t testing.TB, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func ms(v float64) *float64 { return &v }

func sameRTT(got, want model.RTT) bool {
	if got.RTTBelowMS != want.RTTBelowMS || (got.RTTMS == nil) != (want.RTTMS == nil) {
		return false
	}
	return got.RTTMS == nil || *got.RTTMS == *want.RTTMS
}

// The windows-ko files are CP949 output of Korean Windows and the linux files
// come from iputils between network namespaces. Only addresses were replaced.
func TestParsePingCapturedOutput(t *testing.T) {
	cases := []struct {
		file, target string
		want         model.PingSample
	}{
		{"windows-ko-ping-ok", "127.0.0.1", model.PingSample{Status: model.ProbeReply, RTT: model.RTT{RTTMS: ms(0.5), RTTBelowMS: 1}}},
		{"windows-ko-ping6-ok", "::1", model.PingSample{Status: model.ProbeReply, RTT: model.RTT{RTTMS: ms(0.5), RTTBelowMS: 1}}},
		{"windows-ko-ping-timeout", "192.0.2.1", model.PingSample{Status: model.ProbeNoReply}},
		// Windows ends with exit code 0 and "received = 1" here.
		{"windows-ko-ping-ttl-expired", "192.0.2.1", model.PingSample{Status: model.ProbeICMPError, Responder: "203.0.113.1"}},
		{"windows-ko-ping6-send-failed", "2001:db8::1", model.PingSample{Status: model.ProbeSendFailed}},
		{"windows-ko-ping-bad-name", "192.0.2.1", model.PingSample{Status: model.ProbeUnparsed}},
		{"linux-ping-ok", "198.51.100.9", model.PingSample{Status: model.ProbeReply, RTT: model.RTT{RTTMS: ms(0.074)}}},
		{"linux-ping6-ok", "2001:db8:2::9", model.PingSample{Status: model.ProbeReply, RTT: model.RTT{RTTMS: ms(0.057)}}},
		{"linux-ping-timeout", "198.51.100.9", model.PingSample{Status: model.ProbeNoReply}},
		{"linux-ping-ttl-expired", "198.51.100.9", model.PingSample{Status: model.ProbeICMPError, Responder: "192.0.2.1"}},
		{"linux-ping6-ttl-expired", "2001:db8:2::9", model.PingSample{Status: model.ProbeICMPError, Responder: "2001:db8:1::1"}},
		{"linux-ping-unreachable", "198.51.100.77", model.PingSample{Status: model.ProbeICMPError, Responder: "192.0.2.1"}},
		{"linux-ping-no-route", "198.51.100.9", model.PingSample{Status: model.ProbeSendFailed}},
	}
	for _, tc := range cases {
		got := parsePing(fixture(t, tc.file), netip.MustParseAddr(tc.target))
		if got.Status != tc.want.Status || got.Responder != tc.want.Responder || got.Success != (tc.want.Status == model.ProbeReply) || !sameRTT(got.RTT, tc.want.RTT) {
			t.Errorf("%s: %+v rtt=%v", tc.file, got, got.RTTMS)
		}
	}
}

// Written after the documented formats, because these systems were not at hand.
func TestParsePingOtherLanguages(t *testing.T) {
	const v4, v6 = "192.0.2.7", "2001:db8::7"
	windows := func(header, line string) string { return "\r\n" + header + "\r\n" + line + "\r\n\r\nstatistics\r\n" }
	cases := []struct {
		name, target, output string
		rtt                  model.RTT
	}{
		{"english", v4, windows("Pinging 192.0.2.7 with 32 bytes of data:", "Reply from 192.0.2.7: bytes=32 time=12ms TTL=57"), model.RTT{RTTMS: ms(12)}},
		{"english v6", v6, windows("Pinging 2001:db8::7 with 32 bytes of data:", "Reply from 2001:db8::7: time=3ms"), model.RTT{RTTMS: ms(3)}},
		{"german", v4, windows("Ping wird ausgeführt für 192.0.2.7 mit 32 Bytes Daten:", "Antwort von 192.0.2.7: Bytes=32 Zeit<1ms TTL=57"), model.RTT{RTTMS: ms(0.5), RTTBelowMS: 1}},
		{"french", v4, windows("Envoi d’une requête 'Ping'  192.0.2.7 avec 32 octets de données :", "Réponse de 192.0.2.7 : octets=32 temps=12 ms TTL=56"), model.RTT{RTTMS: ms(12)}},
		{"spanish", v4, windows("Haciendo ping a 192.0.2.7 con 32 bytes de datos:", "Respuesta desde 192.0.2.7: bytes=32 tiempo<1m TTL=128"), model.RTT{RTTMS: ms(0.5), RTTBelowMS: 1}},
		{"japanese", v4, windows("192.0.2.7 に ping を送信しています 32 バイトのデータ:", "192.0.2.7 からの応答: バイト数 =32 時間 =8ms TTL=57"), model.RTT{RTTMS: ms(8)}},
		{"russian cp866", v4, windows("192.0.2.7", "\x8e\xe2\xa2\xa5\xe2 \xae\xe2 192.0.2.7: \xe7\xa8\xe1\xab\xae \xa1\xa0\xa9\xe2=32 \xa2\xe0\xa5\xac\xef=41\xac\xe1 TTL=57"), model.RTT{RTTMS: ms(41)}},
		{"macos", v4, "PING 192.0.2.7 (192.0.2.7): 56 data bytes\n64 bytes from 192.0.2.7: icmp_seq=0 ttl=57 time=9.120 ms\n\n--- 192.0.2.7 ping statistics ---\n", model.RTT{RTTMS: ms(9.12)}},
		{"macos v6", v6, "PING6(56=40+8+8 bytes) 2001:db8::1 --> 2001:db8::7\n16 bytes from 2001:db8::7, icmp_seq=0 hlim=57 time=9.120 ms\n\n", model.RTT{RTTMS: ms(9.12)}},
		{"decimal comma", v4, "PING 192.0.2.7 (192.0.2.7) 56(84) bytes of data.\n64 bytes from 192.0.2.7: icmp_seq=1 ttl=57 time=0,034 ms\n\n", model.RTT{RTTMS: ms(0.034)}},
		{"true zero", v4, "PING 192.0.2.7 (192.0.2.7) 56(84) bytes of data.\n64 bytes from 192.0.2.7: icmp_seq=1 ttl=57 time=0.000 ms\n\n", model.RTT{RTTMS: ms(0)}},
	}
	for _, tc := range cases {
		got := parsePing(tc.output, netip.MustParseAddr(tc.target))
		if !got.Success || !sameRTT(got.RTT, tc.rtt) {
			t.Errorf("%s: %+v rtt=%v", tc.name, got, got.RTTMS)
		}
	}
}

func TestParsePingNeverGuesses(t *testing.T) {
	target := netip.MustParseAddr("192.0.2.7")
	for _, output := range []string{
		"", "garbage", "\r\n192.0.2.7\r\n",
		"\r\nPinging 192.0.2.7 with 32 bytes of data:\r\nReply from 192.0.2.7: bytes=32 time=?? TTL=57\r\n\r\n",
		"\r\nPinging 192.0.2.7 with 32 bytes of data:\r\nReply from 192.0.2.7: bytes=32 TTL=57\r\n\r\n",
	} {
		if got := parsePing(output, target); got.Status != model.ProbeUnparsed || got.RTTMS != nil || got.Success {
			t.Errorf("%q: %+v", output, got)
		}
	}
	macTTL := "PING 192.0.2.7 (192.0.2.7): 56 data bytes\n92 bytes from 203.0.113.1: Time to live exceeded\nVr HL TOS  Len   ID Flg  off TTL Pro  cks      Src      Dst\n 4  5  00 5400 9d2c   0 0000  01  01 1f0a 198.51.100.2  192.0.2.7\n\n"
	if got := parsePing(macTTL, target); got.Status != model.ProbeICMPError || got.Responder != "203.0.113.1" {
		t.Errorf("%+v", got)
	}
	unreachable := "\r\nPinging 192.0.2.7 with 32 bytes of data:\r\nReply from 192.0.2.2: Destination host unreachable.\r\n\r\n"
	if got := parsePing(unreachable, target); got.Status != model.ProbeICMPError || got.Success {
		t.Errorf("%+v", got)
	}
}

// Below one millisecond, no reply and a measured zero must stay apart in JSON too.
func TestRTTStatesInJSON(t *testing.T) {
	header := "PING 192.0.2.7 (192.0.2.7) 56(84) bytes of data.\n"
	for output, want := range map[string]string{
		header + "64 bytes from 192.0.2.7: icmp_seq=1 ttl=57 time=0.000 ms\n\n": `{"sequence":0,"success":true,"rtt_ms":0,"status":"reply"}`,
		header + "64 bytes from 192.0.2.7: icmp_seq=1 ttl=57 time<1 ms\n\n":     `{"sequence":0,"success":true,"rtt_ms":0.5,"rtt_below_ms":1,"status":"reply"}`,
		header + "\n---\n": `{"sequence":0,"success":false,"status":"no_reply"}`,
	} {
		data, err := json.Marshal(parsePing(output, netip.MustParseAddr("192.0.2.7")))
		if err != nil || string(data) != want {
			t.Errorf("%s, want %s (%v)", data, want, err)
		}
	}
}

func hopsText(hops []model.TraceHop) string {
	data, _ := json.Marshal(hops)
	return string(data)
}

func TestParseTraceFormats(t *testing.T) {
	cases := []struct {
		name, target, output, want string
		reached                    bool
	}{
		{"korean timeout", "192.0.2.1", fixture(t, "windows-ko-tracert-timeout"),
			`[{"hop":1,"address":"203.0.113.1","rtt_ms":6.333333333333333,"status":"reply","probes":3,"replies":3},{"hop":2,"address":"203.0.113.9","rtt_ms":3.3333333333333335,"status":"reply","probes":3,"replies":3},{"hop":3,"timed_out":true,"status":"no_reply","probes":3},{"hop":4,"timed_out":true,"status":"no_reply","probes":3}]`, false},
		{"korean loopback", "127.0.0.1", fixture(t, "windows-ko-tracert-ok"),
			`[{"hop":1,"address":"127.0.0.1","rtt_ms":0.5,"rtt_below_ms":1,"status":"reply","probes":3,"replies":3}]`, true},
		{"windows partial loss", "192.0.2.7", "  5     *       12 ms     *     192.0.2.7\r\n",
			`[{"hop":5,"address":"192.0.2.7","rtt_ms":12,"status":"reply","probes":3,"replies":1}]`, true},
		{"windows unreachable", "192.0.2.7", "  1  192.0.2.2  reports: Destination host unreachable.\r\n",
			`[{"hop":1,"address":"192.0.2.2","status":"icmp_error"}]`, false},
		{"russian cp866", "192.0.2.7", "  1    <1 \xac\xe1    <1 \xac\xe1     2 \xac\xe1  192.0.2.7 \r\n",
			`[{"hop":1,"address":"192.0.2.7","rtt_ms":1,"status":"reply","probes":3,"replies":3}]`, true},
		{"traceroute", "2001:db8::7", "traceroute to 2001:db8::7 (2001:db8::7), 20 hops max, 80 byte packets\n 1  2001:db8::1  0.341 ms\n 2  *\n 3  2001:db8::7  12.5 ms\n",
			`[{"hop":1,"address":"2001:db8::1","rtt_ms":0.341,"status":"reply","probes":1,"replies":1},{"hop":2,"timed_out":true,"status":"no_reply","probes":1},{"hop":3,"address":"2001:db8::7","rtt_ms":12.5,"status":"reply","probes":1,"replies":1}]`, true},
		{"traceroute unreachable", "192.0.2.7", " 1  192.0.2.2  3004.1 ms !H\n",
			`[{"hop":1,"address":"192.0.2.2","rtt_ms":3004.1,"status":"icmp_error","probes":1,"replies":1,"note":"!H"}]`, false},
		{"tracepath", "192.0.2.7", " 1?: [LOCALHOST]                      pmtu 1500\n 1:  198.51.100.1                                          0.500ms \n 1:  198.51.100.1                                          1.500ms \n 2:  no reply\n 3:  192.0.2.7                                             12.0ms asymm  4 reached\n     Resume: pmtu 1500 hops 3 back 4 \n",
			`[{"hop":1,"address":"198.51.100.1","rtt_ms":1,"status":"reply","probes":2,"replies":2},{"hop":2,"timed_out":true,"status":"no_reply","probes":1},{"hop":3,"address":"192.0.2.7","rtt_ms":12,"status":"reply","probes":1,"replies":1}]`, true},
		{"unknown hop text", "192.0.2.7", " 1  something else\n", `[{"hop":1,"status":"unparsed"}]`, false},
	}
	for _, tc := range cases {
		got := parseTrace(tc.output, netip.MustParseAddr(tc.target), 20)
		if text := hopsText(got.Hops); text != tc.want || got.Reached != tc.reached || got.Unparsed {
			t.Errorf("%s: reached=%v\n got %s\nwant %s", tc.name, got.Reached, text, tc.want)
		}
	}
	if got := parseTrace("nothing here\n", netip.MustParseAddr("192.0.2.7"), 20); !got.Unparsed || got.Reached {
		t.Errorf("%+v", got)
	}
}

func TestSummaryLeavesUnparsedOutOfLoss(t *testing.T) {
	statuses := []model.ProbeStatus{model.ProbeReply, model.ProbeNoReply, model.ProbeUnparsed, model.ProbeUnparsed}
	var result model.PingResult
	err := collectSamples(context.Background(), &result, len(statuses), func() model.PingSample {
		sample := model.PingSample{Status: statuses[len(result.Samples)]}
		if sample.Status == model.ProbeReply {
			sample.Success, sample.RTTMS = true, ms(3)
		}
		return sample
	})
	if err != nil || result.Sent != 4 || result.Received != 1 || result.Unparsed != 2 || result.LossPercent != 50 {
		t.Fatalf("%v %+v", err, result)
	}
}

func TestInterruptedProbeIsNotALoss(t *testing.T) {
	run := func(ctx context.Context, stop func(), interruptAt int) (model.PingResult, error) {
		var result model.PingResult
		err := collectSamples(ctx, &result, 5, func() model.PingSample {
			if len(result.Samples) == interruptAt {
				stop()
				<-ctx.Done()
				return model.PingSample{Status: model.ProbeNoReply}
			}
			return model.PingSample{Success: true, Status: model.ProbeReply, RTT: model.RTT{RTTMS: ms(1)}}
		})
		return result, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	got, err := run(ctx, cancel, 2)
	if !errors.Is(err, context.Canceled) || got.Sent != 2 || got.LossPercent != 0 || !got.Incomplete {
		t.Fatalf("cancelled: %v %+v", err, got)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if got, err = run(ctx, func() {}, 2); err != nil || got.Sent != 2 || !got.Incomplete {
		t.Fatalf("deadline: %v %+v", err, got)
	}
}
