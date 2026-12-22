package platform

import (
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
