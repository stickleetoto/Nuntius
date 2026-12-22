// Package pki issues the certificates of one private hub. It uses only the
// standard library and never leaves the hub's own trust domain.
package pki

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"strings"
	"time"
)

const (
	AuthorityLifetime = 10 * 365 * 24 * time.Hour
	ServerLifetime    = 90 * 24 * time.Hour

	// authorityBackdate covers devices whose clock is slow, for example because
	// it runs in another time zone.
	authorityBackdate = 24 * time.Hour
	// serverBackdate lets a slow device return after a restart of the hub. With
	// ServerLifetime it stays below the 398 days that browsers accept.
	serverBackdate = 300 * 24 * time.Hour
	// nodeBackdate covers small corrections of the hub clock.
	nodeBackdate = 5 * time.Minute

	nodeURI = "nuntius:node:"
)

// Authority signs certificates for one hub and its devices.
type Authority struct {
	Certificate *x509.Certificate
	key         crypto.Signer
}

func NewAuthority(now time.Time) (*Authority, error) {
	key, err := NewKey()
	if err != nil {
		return nil, err
	}
	template := &x509.Certificate{
		SerialNumber:          newSerial(),
		Subject:               pkix.Name{CommonName: "Nuntius private hub"},
		NotBefore:             now.Add(-authorityBackdate),
		NotAfter:              now.Add(AuthorityLifetime),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		return nil, err
	}
	certificate, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &Authority{Certificate: certificate, key: key}, nil
}

func NewKey() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }

func newSerial() *big.Int {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		panic("nuntius: system random source failed: " + err.Error())
	}
	raw[0] &= 0x7f // RFC 5280 serial numbers are positive.
	raw[0] |= 0x40
	return new(big.Int).SetBytes(raw)
}

// Serial is the text form stored in registries and audit entries.
func Serial(c *x509.Certificate) string { return c.SerialNumber.Text(16) }

// IssueServer returns a certificate for the hub's own listeners.
func (a *Authority) IssueServer(hosts []string, now time.Time) (tls.Certificate, error) {
	key, err := NewKey()
	if err != nil {
		return tls.Certificate{}, err
	}
	start := now.Add(-serverBackdate)
	if start.Before(a.Certificate.NotBefore) {
		start = a.Certificate.NotBefore
	}
	template := &x509.Certificate{
		SerialNumber: newSerial(),
		Subject:      pkix.Name{CommonName: "Nuntius hub"},
		NotBefore:    start,
		NotAfter:     now.Add(ServerLifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, host)
		}
	}
	certificate, err := a.sign(template, key.Public())
	if err != nil {
		return tls.Certificate{}, err
	}
	// The authority is included so a first-time device can match its fingerprint.
	return tls.Certificate{Certificate: [][]byte{certificate.Raw, a.Certificate.Raw}, PrivateKey: key, Leaf: certificate}, nil
}

// IssueNode signs a device's request. Only its public key is taken from the
// request; every name and usage is set here.
func (a *Authority) IssueNode(request *x509.CertificateRequest, nodeID string, now time.Time, lifetime time.Duration) (*x509.Certificate, error) {
	if err := request.CheckSignature(); err != nil {
		return nil, fmt.Errorf("certificate request signature: %w", err)
	}
	key, ok := request.PublicKey.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("certificate request must use an ECDSA P-256 key")
	}
	return a.sign(&x509.Certificate{
		SerialNumber: newSerial(),
		Subject:      pkix.Name{CommonName: nodeID},
		URIs:         []*url.URL{{Scheme: "nuntius", Opaque: "node:" + nodeID}},
		NotBefore:    now.Add(-nodeBackdate),
		NotAfter:     now.Add(lifetime),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}, key)
}

func (a *Authority) sign(template *x509.Certificate, key crypto.PublicKey) (*x509.Certificate, error) {
	template.BasicConstraintsValid = true
	der, err := x509.CreateCertificate(rand.Reader, template, a.Certificate, key, a.key)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

// NodeID reads the device ID from a certificate that was already verified.
func NodeID(c *x509.Certificate) (string, bool) {
	if len(c.URIs) != 1 {
		return "", false
	}
	return strings.CutPrefix(c.URIs[0].String(), nodeURI)
}

func NewRequest(key crypto.Signer) ([]byte, error) {
	return x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
}

// Fingerprint is the SHA-256 digest of the certificate.
func Fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (a *Authority) Pool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(a.Certificate)
	return pool
}

// PinnedConfig trusts exactly one authority, known only by its fingerprint. It
// is used once, before the device has the authority certificate. The server
// certificate must be valid for all names, of which the first is dialed.
func PinnedConfig(fingerprint, serverName string, more ...string) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		ServerName: serverName,
		// The default verification needs the authority certificate in advance.
		// VerifyConnection below performs the full check instead.
		InsecureSkipVerify: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) < 2 {
				return errors.New("hub did not send its authority certificate")
			}
			authority := state.PeerCertificates[len(state.PeerCertificates)-1]
			if fingerprint == "" || Fingerprint(authority) != fingerprint {
				return errors.New("this is not the hub that issued the code")
			}
			roots := x509.NewCertPool()
			roots.AddCert(authority)
			_, err := state.PeerCertificates[0].Verify(x509.VerifyOptions{
				DNSName: serverName, Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			})
			for _, name := range more {
				if err == nil {
					err = state.PeerCertificates[0].VerifyHostname(name)
				}
			}
			return err
		},
	}
}

// EncodePEM writes a private key followed by certificates.
func EncodePEM(key crypto.PrivateKey, certificates ...*x509.Certificate) ([]byte, error) {
	var out []byte
	if key != nil {
		der, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			return nil, err
		}
		out = pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	}
	for _, c := range certificates {
		out = append(out, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})...)
	}
	return out, nil
}

// DecodeCertificates reads every certificate block and ignores keys.
func DecodeCertificates(data []byte) ([]*x509.Certificate, error) {
	var out []*x509.Certificate
	for {
		block, rest := pem.Decode(data)
		if block == nil {
			break
		}
		if block.Type == "CERTIFICATE" {
			c, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
		data = rest
	}
	if len(out) == 0 {
		return nil, errors.New("no certificate found")
	}
	return out, nil
}

// DecodeAuthority loads an authority written by EncodePEM.
func DecodeAuthority(data []byte) (*Authority, error) {
	pair, err := tls.X509KeyPair(data, data)
	if err != nil {
		return nil, err
	}
	certificate, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return nil, err
	}
	key, ok := pair.PrivateKey.(crypto.Signer)
	if !ok || !certificate.IsCA {
		return nil, errors.New("not a hub authority")
	}
	return &Authority{Certificate: certificate, key: key}, nil
}

// Encode returns the authority certificate and its private key.
func (a *Authority) Encode() ([]byte, error) { return EncodePEM(a.key, a.Certificate) }
