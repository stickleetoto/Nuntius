package hub

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/core/service"
	"nuntius/internal/hubapi"
	"nuntius/internal/pki"
	"nuntius/internal/storage/hubstore"
)

// BenchmarkReport measures one stored report without the TLS handshake. Flushing
// to disk dominates, so results depend on the storage device.
func BenchmarkReport(b *testing.B) {
	for _, devices := range []int{10, 1000} {
		b.Run(fmt.Sprintf("devices=%d", devices), func(b *testing.B) {
			store := hubstore.New(b.TempDir())
			authority, err := store.Init(ctx, hubstore.Config{CertificateDays: 90})
			if err != nil {
				b.Fatal(err)
			}
			certificates := make([]*x509.Certificate, devices)
			ids := make([]string, devices)
			key, _ := pki.NewKey()
			der, _ := pki.NewRequest(key)
			request, _ := x509.ParseCertificateRequest(der)
			if err := store.Update(ctx, func(state *hubstore.State) error {
				for i := range devices {
					ids[i] = service.NewID("node")
					certificates[i], err = authority.IssueNode(request, ids[i], time.Now(), time.Hour)
					if err != nil {
						return err
					}
					state.Nodes = append(state.Nodes, model.HubNode{Node: model.Node{ID: ids[i], Alias: fmt.Sprint("d", i)}, State: model.HubNodeActive,
						Certificates: []model.IssuedCertificate{issued(certificates[i], time.Now())}})
				}
				return nil
			}); err != nil {
				b.Fatal(err)
			}
			s, err := New(ctx, Options{Store: store, Listen: "127.0.0.1:0", Limits: Limits{RequestsPerMinute: 1e9, BytesPerMinute: 1e12, EnrollPerMinute: 1}, Log: io.Discard})
			if err != nil {
				b.Fatal(err)
			}
			defer s.report.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for i := range b.N {
				n := i % devices
				o, _ := json.Marshal(service.BuildObservation(ids[n], model.NetworkState{CapturedAt: time.Now(), OS: "linux", Arch: "arm64"}, service.LinkFacts{}, model.DetailBasic))
				body, _ := json.Marshal(hubapi.ReportRequest{Protocol: 1, SentAt: time.Now(), IntervalSeconds: 300, Observations: []json.RawMessage{o}})
				r := httptest.NewRequest(http.MethodPost, hubapi.PathReport, bytes.NewReader(body))
				r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{certificates[n]}}
				w := httptest.NewRecorder()
				s.handleReport(w, r)
				if w.Code != http.StatusOK {
					b.Fatal(w.Code, w.Body)
				}
			}
		})
	}
}

// BenchmarkCompare reads one week of measurements of two devices, taken every
// five minutes.
func BenchmarkCompare(b *testing.B) {
	const perDevice = 7 * 24 * 12
	store := hubstore.New(b.TempDir())
	if _, err := store.Init(ctx, hubstore.Config{CertificateDays: 90}); err != nil {
		b.Fatal(err)
	}
	start := time.Now().Add(-perDevice * 5 * time.Minute)
	if err := store.Update(ctx, func(state *hubstore.State) error {
		for _, alias := range []string{"a", "b"} {
			state.Nodes = append(state.Nodes, model.HubNode{Node: model.Node{ID: service.NewID("node"), Alias: alias}, State: model.HubNodeActive})
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	state, _ := store.State(ctx)
	var saving sync.WaitGroup
	for _, node := range state.Nodes {
		saving.Add(1)
		go func() {
			defer saving.Done()
			for i := range perDevice {
				at, rtt := start.Add(time.Duration(i)*5*time.Minute), 1.5
				report := model.CheckReport{Profile: "nas", Host: "nas.example", StartedAt: at, Checks: []model.ProfileCheck{
					{Check: "dns", Status: model.CheckPass, DNS: &model.DNSComparison{Resolvers: []model.DNSResolverResult{{DNSResolver: model.DNSResolver{Source: model.ResolverSystem}, Answers: []model.DNSAnswer{{Type: model.DNSTypeA, Outcome: model.DNSAnswered, DurationMS: 2}}}}}},
					{Check: "ping", Status: model.CheckPass, Ping: &model.PingResult{Sent: 1, Received: 1, Samples: []model.PingSample{{Success: true, RTT: model.RTT{RTTMS: &rtt}}}}},
				}}
				if _, err := store.SaveMeasurement(ctx, model.HubMeasurement{ReceivedAt: at, Clock: &model.ClockEstimate{ErrorMS: 5}, Measurement: service.BuildMeasurement(node.ID, report)}); err != nil {
					b.Error(err)
					return
				}
			}
		}()
	}
	saving.Wait()
	b.Run("week", func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			result, err := Compare(ctx, store, "a", "b", "nas", start)
			if err != nil || len(result.Metrics) != 2 || !result.Metrics[0].Comparable {
				b.Fatalf("%v %+v", err, result)
			}
		}
	})
}
