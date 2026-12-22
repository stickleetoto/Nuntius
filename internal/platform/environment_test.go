package platform

import (
	"errors"
	"net"
	"reflect"
	"testing"

	"nuntius/internal/core/model"
)

func TestProxyNamesOnly(t *testing.T) {
	got := proxyVariables(func(key string) string {
		return map[string]string{"https_proxy": "http://secret:secret@host", "NO_PROXY": "private", "HTTP_PROXY": " "}[key]
	})
	if !reflect.DeepEqual(got, []string{"HTTPS_PROXY", "NO_PROXY"}) {
		t.Fatal(got)
	}
}

func TestIWDetails(t *testing.T) {
	data := "Connected to 11:22:33:44:55:66 (on wlan0)\n SSID: School: 5G\n freq: 5180\n signal: -46 dBm\n tx bitrate: 866.7 MBit/s VHT"
	var link model.Link
	parseIWLink(data, &link, false)
	if link.WiFi.SSID != "" || link.WiFi.BSSID != "" || link.WiFi.FrequencyMHz != 5180 || link.WiFi.Signal != "-46 dBm" || link.SpeedMbps != 866.7 {
		t.Fatal(link.WiFi)
	}
	parseIWLink(data, &link, true)
	if link.WiFi.SSID != "School: 5G" || link.WiFi.BSSID != "11:22:33:44:55:66" {
		t.Fatal(link.WiFi)
	}
}

func TestWindowsDetails(t *testing.T) {
	r := model.EnvironmentReport{Links: []model.Link{{Name: "Wi-Fi", Index: 7}}}
	if !parseWindowsReport(`{"Adapters":[{"ifIndex":7,"TransmitLinkSpeed":1441000000}],"Dhcp":[{"InterfaceIndex":7,"Mode":"Enabled"}],"Profiles":[{"Name":"Private","State":"False"},{"Name":"Public","State":"NotConfigured"}]}`, &r) {
		t.Fatal("decode")
	}
	if r.Links[0].SpeedMbps != 1441 || r.Links[0].DHCPv4 != "enabled" || r.Firewalls[0].State != "disabled" || r.Firewalls[1].State != "unknown" {
		t.Fatal(r)
	}
	data := "이름 : Wi-Fi\r\n SSID : 학교:5G\r\n AP BSSID : 01:02:03:04:05:06\r\n 신호 : 85%\r\n 채널 : 36\n Name : other\n SSID : wrong"
	parseWLAN(data, &r, false)
	w := r.Links[0].WiFi
	if w.SSID != "" || w.BSSID != "" || w.Signal != "85%" || w.Channel != 36 {
		t.Fatal(w)
	}
	parseWLAN(data, &r, true)
	w = r.Links[0].WiFi
	if w.SSID != "학교:5G" || w.BSSID != "01:02:03:04:05:06" {
		t.Fatal(w)
	}
}

func TestMacHardwareAndMedia(t *testing.T) {
	got := wifiDevices("Hardware Port: Wi-Fi\nDevice: en1\n\nHardware Port: USB\nDevice: en0")
	if len(got) != 1 || !got["en1"] {
		t.Fatal(got)
	}
	for out, want := range map[string]float64{"media: autoselect (1000baseT <full-duplex>)": 1000, " media: 2.5Gbase-T": 2500, "media: autoselect": 0} {
		if macMediaSpeed(out) != want {
			t.Fatal(out)
		}
	}
}

func TestPartialEnvironmentOnInterfaceFailure(t *testing.T) {
	r := model.EnvironmentReport{ProxyVariables: []string{"HTTP_PROXY"}}
	collectLinks(&r, func() ([]net.Interface, error) { return nil, errors.New("unavailable") })
	if len(r.Warnings) != 1 || len(r.Links) != 0 || len(r.ProxyVariables) != 1 {
		t.Fatal(r)
	}
}

// Captured on a Korean Windows 10 PC without a wireless adapter. The netsh
// command exits with status 1 and must leave Wi-Fi unknown, not disconnected.
func TestStoppedWLANServiceStaysUnknown(t *testing.T) {
	for _, out := range []string{
		"무선 자동 구성 서비스(wlansvc)가 실행되고 있지 않습니다.\r\n",
		"The Wireless AutoConfig Service (wlansvc) is not running.\r\n",
	} {
		r := model.EnvironmentReport{Links: []model.Link{{Name: "Wi-Fi", Up: true}}}
		parseWLAN(out, &r, true)
		if r.Links[0].WiFi != nil || hasSSID(r.Links) {
			t.Fatalf("%#v", r.Links[0])
		}
	}
}
