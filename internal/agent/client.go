package agent

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"

	"nuntius/internal/hubapi"
	"nuntius/internal/pki"
)

const (
	DefaultReportPort = "8743"
	DefaultEnrollPort = "8744"

	requestTimeout   = 30 * time.Second
	maxResponseBytes = 1 << 20
	maxRetryAfter    = time.Hour
)

// HubError is an answer from the hub, as opposed to a connection problem.
type HubError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *HubError) Error() string { return fmt.Sprintf("hub: %s (%s)", e.Message, e.Code) }

// Refused reports that this device must enroll again before it can continue.
func (e *HubError) Refused() bool {
	return e.Code == hubapi.CodeRevoked || e.Code == hubapi.CodeUnknownNode
}

// invalidContent reports that the hub read the request and will never accept
// it. Every other problem may pass, so nothing may be deleted because of it.
func invalidContent(err error) bool {
	var answer *HubError
	return errors.As(err, &answer) && answer.Code == hubapi.CodeInvalid &&
		(answer.Status == http.StatusBadRequest || answer.Status == http.StatusRequestEntityTooLarge)
}

// newClient ignores proxy settings and redirects: a device talks only to the
// address given at enrollment.
func newClient(config *tls.Config) *http.Client {
	return &http.Client{
		Timeout: requestTimeout,
		Transport: &http.Transport{
			TLSClientConfig:     config,
			TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns:        1,
			// Shorter than the idle timeout of the hub, so a request never
			// meets a connection that the hub is closing.
			IdleConnTimeout: 30 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func call(ctx context.Context, client *http.Client, address, path string, body, into any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+address+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", "nuntius")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	text, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return err
	}
	if len(text) > maxResponseBytes {
		return errors.New("hub answer is too large")
	}
	if response.StatusCode != http.StatusOK {
		var failure hubapi.ErrorResponse
		if json.Unmarshal(text, &failure) != nil || failure.Code == "" {
			return fmt.Errorf("unexpected answer from %s: HTTP %d", address, response.StatusCode)
		}
		seconds, _ := strconv.Atoi(response.Header.Get("Retry-After"))
		wait := min(max(time.Duration(seconds)*time.Second, 0), maxRetryAfter)
		return &HubError{Status: response.StatusCode, Code: printable(failure.Code), Message: printable(failure.Message), RetryAfter: wait}
	}
	if err := json.Unmarshal(text, into); err != nil {
		return fmt.Errorf("answer from %s: %w", address, err)
	}
	return nil
}

// printable keeps text from the hub from controlling a terminal or filling a log.
func printable(text string) string {
	clean := []rune(strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, text))
	return string(clean[:min(len(clean), 200)])
}

func withPort(address, port string) (string, error) {
	if address == "" {
		return "", errors.New("hub address is required")
	}
	host, given, err := net.SplitHostPort(address)
	if err != nil {
		if ip := net.ParseIP(address); ip != nil {
			return net.JoinHostPort(ip.String(), port), nil
		}
		if host, given, err = net.SplitHostPort(address + ":" + port); err != nil {
			return "", fmt.Errorf("hub address %q must be a host name or address with an optional port", address)
		}
	}
	if n, err := strconv.ParseUint(given, 10, 16); err != nil || n == 0 || host == "" {
		return "", fmt.Errorf("hub address %q must be a host name or address with an optional port", address)
	}
	return net.JoinHostPort(host, given), nil
}

type EnrollOptions struct {
	// Hub is the enrollment address. Port 8744 is assumed.
	Hub  string
	Code string
	// ReportAddress overrides the address reports go to, for example behind
	// port forwarding.
	ReportAddress string
	// Replace allows leaving the current hub.
	Replace bool
	Version string
}

// Enroll exchanges a one-time code for a certificate. The private key never
// leaves the device. After a lost answer the same code works again.
func (s *Store) Enroll(ctx context.Context, nodeID string, o EnrollOptions) (Credentials, error) {
	none := Credentials{}
	secret, fingerprint, err := hubapi.ParseCode(o.Code)
	if err != nil {
		return none, err
	}
	old, err := s.Credentials()
	switch {
	case errors.Is(err, ErrNotEnrolled):
	case !o.Replace && err != nil:
		return none, err
	case !o.Replace:
		return none, fmt.Errorf("this device is already enrolled at %s; add --replace to enroll again", old.Hub)
	}
	address, err := withPort(o.Hub, DefaultEnrollPort)
	if err != nil {
		return none, err
	}
	host, _, _ := net.SplitHostPort(address)
	report, reportHosts := "", []string{}
	if o.ReportAddress != "" {
		if report, err = withPort(o.ReportAddress, DefaultReportPort); err != nil {
			return none, err
		}
		reportHost, _, _ := net.SplitHostPort(report)
		reportHosts = append(reportHosts, reportHost)
	}
	key, err := s.enrollmentKey(ctx, secret)
	if err != nil {
		return none, err
	}
	csr, err := pki.NewRequest(key)
	if err != nil {
		return none, err
	}
	// Both ports use one certificate, so a wrong report address shows up before
	// the code is used.
	client := newClient(pki.PinnedConfig(fingerprint, host, reportHosts...))
	defer client.CloseIdleConnections()
	var answer hubapi.EnrollResponse
	if err := call(ctx, client, address, hubapi.PathEnroll, hubapi.EnrollRequest{
		Protocol: hubapi.Protocol, Code: o.Code, NodeID: nodeID, OS: runtime.GOOS, Arch: runtime.GOARCH, ToolVersion: o.Version, Request: csr,
	}, &answer); err != nil {
		if wrong := new(x509.HostnameError); errors.As(err, wrong) {
			err = fmt.Errorf("%w; add %s on the hub with nuntius hub hosts and restart it", err, wrong.Host)
		} else if !errors.As(err, new(*HubError)) {
			err = fmt.Errorf("%w (you can enter the same code again until it expires)", err)
		}
		return none, err
	}
	if report == "" {
		if answer.ReportPort < 1 || answer.ReportPort > 65535 {
			return none, errors.New("hub sent an invalid report port")
		}
		report = net.JoinHostPort(host, strconv.Itoa(answer.ReportPort))
	}
	next := Credentials{Hub: report, NodeID: nodeID, Alias: answer.Alias, Authority: answer.Authority}
	authority, err := next.authority()
	if err != nil {
		return none, err
	}
	if pki.Fingerprint(authority) != fingerprint {
		return none, errors.New("hub sent a different authority certificate than the code names")
	}
	if next.Identity, err = checkedIdentity(key, answer.Certificate, authority, nodeID); err != nil {
		return none, err
	}
	previous, err := old.authority()
	otherHub := old.Authority != "" && (err != nil || pki.Fingerprint(previous) != fingerprint)
	return next, s.adopt(ctx, next, otherHub)
}

// checkedIdentity makes sure that a new certificate works before it replaces
// anything. The validity period is not checked: the hub decides with its own
// clock, and the handshake already failed if the local clock is far off.
func checkedIdentity(key *ecdsa.PrivateKey, text string, authority *x509.Certificate, nodeID string) (string, error) {
	certificates, err := pki.DecodeCertificates([]byte(text))
	if err != nil {
		return "", fmt.Errorf("certificate from hub: %w", err)
	}
	certificate := certificates[0]
	if id, ok := pki.NodeID(certificate); !ok || id != nodeID {
		return "", errors.New("hub issued a certificate for another device")
	}
	if public, ok := certificate.PublicKey.(*ecdsa.PublicKey); !ok || !public.Equal(&key.PublicKey) {
		return "", errors.New("hub issued a certificate for another key")
	}
	if err := certificate.CheckSignatureFrom(authority); err != nil {
		return "", fmt.Errorf("certificate from hub: %w", err)
	}
	return newIdentity(key, certificate)
}
