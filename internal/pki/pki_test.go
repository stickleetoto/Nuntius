package pki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func authority(t *testing.T) *Authority {
	t.Helper()
	a, err := NewAuthority(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func request(t *testing.T, key *ecdsa.PrivateKey) *x509.CertificateRequest {
	t.Helper()
	der, err := NewRequest(key)
	if err != nil {
		t.Fatal(err)
	}
	r, err := x509.ParseCertificateRequest(der)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestNodeCertificate(t *testing.T) {
	a := authority(t)
	key, _ := NewKey()
	c, err := a.IssueNode(request(t, key), "node-1", time.Now(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if id, ok := NodeID(c); !ok || id != "node-1" {
		t.Fatal(id, ok)
	}
	verify := func(usage x509.ExtKeyUsage, at time.Time) error {
		_, err := c.Verify(x509.VerifyOptions{Roots: a.Pool(), KeyUsages: []x509.ExtKeyUsage{usage}, CurrentTime: at})
		return err
	}
	if err := verify(x509.ExtKeyUsageClientAuth, time.Now()); err != nil {
		t.Fatal(err)
	}
	if verify(x509.ExtKeyUsageServerAuth, time.Now()) == nil {
		t.Fatal("device certificate can impersonate the hub")
	}
	if verify(x509.ExtKeyUsageClientAuth, time.Now().Add(2*time.Hour)) == nil {
		t.Fatal("expired certificate accepted")
	}
	if c.IsCA {
		t.Fatal("device certificate can sign others")
	}
}

func TestIssueNodeRejectsBadRequests(t *testing.T) {
	a := authority(t)
	weak, _ := ecdsa.GenerateKey(elliptic.P224(), rand.Reader)
	if _, err := a.IssueNode(request(t, weak), "node-1", time.Now(), time.Hour); err == nil {
		t.Fatal("accepted another curve")
	}
	key, _ := NewKey()
	other, _ := NewKey()
	forged := request(t, key)
	forged.PublicKey = other.Public()
	if _, err := a.IssueNode(forged, "node-1", time.Now(), time.Hour); err == nil {
		t.Fatal("accepted a request without proof of the key")
	}
}

func TestAuthorityRoundTrip(t *testing.T) {
	a := authority(t)
	data, err := a.Encode()
	if err != nil {
		t.Fatal(err)
	}
	b, err := DecodeAuthority(data)
	if err != nil || Fingerprint(a.Certificate) != Fingerprint(b.Certificate) {
		t.Fatal(err)
	}
	server, err := b.IssueServer([]string{"localhost"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := EncodePEM(server.PrivateKey, server.Leaf)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeAuthority(leaf); err == nil {
		t.Fatal("loaded a server certificate as an authority")
	}
}

func TestServerCertificateStartsWithTheAuthority(t *testing.T) {
	created := time.Now().Truncate(time.Second)
	a, err := NewAuthority(created)
	if err != nil {
		t.Fatal(err)
	}
	day := 24 * time.Hour
	for age, start := range map[time.Duration]time.Time{
		0:          created.Add(-authorityBackdate),
		100 * day:  created.Add(-authorityBackdate),
		1000 * day: created.Add(700 * day),
	} {
		now := created.Add(age)
		c, err := a.IssueServer([]string{"hub.test"}, now)
		if err != nil {
			t.Fatal(err)
		}
		if !c.Leaf.NotBefore.Equal(start) || !c.Leaf.NotAfter.Equal(now.Add(ServerLifetime)) || c.Leaf.NotAfter.Sub(c.Leaf.NotBefore) > 398*day {
			t.Error(age, c.Leaf.NotBefore, c.Leaf.NotAfter)
		}
		// A device that is behind, but not older than the authority.
		if _, err := c.Leaf.Verify(x509.VerifyOptions{Roots: a.Pool(), DNSName: "hub.test", CurrentTime: start.Add(time.Minute)}); err != nil {
			t.Error(age, err)
		}
	}
}

// dial returns the client's handshake result against a server certificate.
func dial(t *testing.T, server tls.Certificate, client *tls.Config) error {
	t.Helper()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{server}})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		io.Copy(io.Discard, conn)
		conn.Close()
	}()
	raw, err := net.DialTimeout("tcp", listener.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	return tls.Client(raw, client).Handshake()
}

func TestPinnedConfig(t *testing.T) {
	a, impostor := authority(t), authority(t)
	good, _ := a.IssueServer([]string{"hub.test"}, time.Now())
	pin := Fingerprint(a.Certificate)
	if err := dial(t, good, PinnedConfig(pin, "hub.test")); err != nil {
		t.Fatal(err)
	}
	if err := dial(t, good, PinnedConfig(pin, "other.test")); err == nil {
		t.Fatal("wrong host name accepted")
	}
	fake, _ := impostor.IssueServer([]string{"hub.test"}, time.Now())
	if err := dial(t, fake, PinnedConfig(pin, "hub.test")); err == nil || !strings.Contains(err.Error(), "not the hub") {
		t.Fatal(err)
	}
	// Appending the genuine public authority must not help an impostor.
	fake.Certificate = append(fake.Certificate[:1], a.Certificate.Raw)
	if err := dial(t, fake, PinnedConfig(pin, "hub.test")); err == nil {
		t.Fatal("chain that does not lead to the authority accepted")
	}
	expired, _ := a.IssueServer([]string{"hub.test"}, time.Now().Add(-2*ServerLifetime))
	if err := dial(t, expired, PinnedConfig(pin, "hub.test")); err == nil {
		t.Fatal("expired hub certificate accepted")
	}
	// A device certificate from the same authority is not a hub.
	key, _ := NewKey()
	device, _ := a.IssueNode(request(t, key), "node-1", time.Now(), time.Hour)
	asHub := tls.Certificate{Certificate: [][]byte{device.Raw, a.Certificate.Raw}, PrivateKey: key}
	if err := dial(t, asHub, PinnedConfig(pin, "hub.test")); err == nil {
		t.Fatal("device certificate accepted as hub")
	}
	if err := dial(t, good, PinnedConfig("", "hub.test")); err == nil {
		t.Fatal("empty pin accepted")
	}
}
