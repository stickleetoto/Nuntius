package hub

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"nuntius/internal/core/model"
	"nuntius/internal/hubapi"
	"nuntius/internal/pki"
	"nuntius/internal/storage/hubstore"
)

const enrollSources = 6

const (
	DefaultListen       = "127.0.0.1:8743"
	DefaultEnrollListen = "127.0.0.1:8744"

	maxReportConnections = 256
	maxEnrollConnections = 16
	// A device needs one, and a second one while it changes its certificate.
	maxDeviceConnections = 4
	shutdownGrace        = 5 * time.Second
)

// Limits apply to each device separately. EnrollPerMinute applies to each source
// address, and enrollSources times that amount to all of them together.
type Limits struct {
	RequestsPerMinute float64
	BytesPerMinute    float64
	EnrollPerMinute   float64
}

var DefaultLimits = Limits{RequestsPerMinute: 30, BytesPerMinute: 4 << 20, EnrollPerMinute: 10}

type Options struct {
	Store  *hubstore.Store
	Listen string
	// EnrollListen is empty when no device may enroll.
	EnrollListen string
	AllowRemote  bool
	Limits       Limits
	Log          io.Writer
	Now          func() time.Time
}

// Server accepts reports on one port and enrollment on another. Every
// connection to the report port needs a certificate from this hub.
type Server struct {
	store     *hubstore.Store
	authority *pki.Authority
	config    hubstore.Config
	now       func() time.Time
	log       func(format string, args ...any)
	audit     *auditor

	requests, bytes, enrollments, allEnrollments *limiter
	connections                                  *deviceSlots

	report, enroll net.Listener

	certMu sync.Mutex
	cert   *tls.Certificate
}

// New checks the configuration and binds the ports. It fails before listening
// on a remote address without explicit permission and a usable certificate name.
func New(ctx context.Context, o Options) (*Server, error) {
	authority, err := o.Store.Authority(ctx)
	if err != nil {
		return nil, err
	}
	config, err := o.Store.Config(ctx)
	if err != nil {
		return nil, err
	}
	// Without this check every device would get an error until someone looks.
	if _, err := o.Store.State(ctx); err != nil {
		return nil, err
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Log == nil {
		o.Log = io.Discard
	}
	if o.Limits == (Limits{}) {
		o.Limits = DefaultLimits
	}
	logger := log.New(o.Log, "", log.LstdFlags)
	s := &Server{
		store: o.Store, authority: authority, config: config, now: func() time.Time { return o.Now().UTC() }, log: logger.Printf,
		requests:       newLimiter(max(o.Limits.RequestsPerMinute/3, 1), o.Limits.RequestsPerMinute),
		bytes:          newLimiter(o.Limits.BytesPerMinute, o.Limits.BytesPerMinute),
		enrollments:    newLimiter(o.Limits.EnrollPerMinute, o.Limits.EnrollPerMinute),
		allEnrollments: newLimiter(enrollSources*o.Limits.EnrollPerMinute, enrollSources*o.Limits.EnrollPerMinute),
		connections:    &deviceSlots{open: map[string]int{}, max: maxDeviceConnections},
	}
	s.audit = &auditor{store: o.Store, log: s.log, groups: map[string]*refusals{}}
	if s.now().After(authority.Certificate.NotAfter) {
		return nil, errors.New("the hub authority has expired")
	}
	for _, address := range []string{o.Listen, o.EnrollListen} {
		if address != "" {
			if err := checkListen(address, o.AllowRemote, config.Hosts); err != nil {
				return nil, err
			}
		}
	}
	if s.report, err = net.Listen("tcp", o.Listen); err != nil {
		return nil, err
	}
	s.report = newLimitListener(s.report, maxReportConnections)
	if o.EnrollListen != "" {
		enroll, err := net.Listen("tcp", o.EnrollListen)
		if err != nil {
			s.report.Close()
			return nil, err
		}
		s.enroll = newLimitListener(enroll, maxEnrollConnections)
	}
	o.Store.RemoveStale()
	return s, nil
}

func checkListen(address string, allowRemote bool, hosts []string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("listen address %q: %w", address, err)
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return fmt.Errorf("listen address %q has no valid port", address)
	}
	if isLoopback(host) {
		return nil
	}
	if !allowRemote {
		return fmt.Errorf("%s accepts connections from other machines; add --allow-remote if you want that", address)
	}
	if !slices.ContainsFunc(hosts, func(h string) bool { return !isLoopback(h) }) {
		return errors.New("devices could not verify this hub: set its name or address first with nuntius hub hosts <name>[,<name>]")
	}
	return nil
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) ReportAddr() net.Addr { return s.report.Addr() }

// EnrollAddr returns nil when enrollment is closed.
func (s *Server) EnrollAddr() net.Addr {
	if s.enroll == nil {
		return nil
	}
	return s.enroll.Addr()
}

// Run serves until ctx ends, then lets running requests finish.
func (s *Server) Run(ctx context.Context) error {
	base := &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}, GetCertificate: s.certificate, Time: s.now}
	reports := http.NewServeMux()
	reports.HandleFunc("POST "+hubapi.PathReport, s.handleReport)
	reports.HandleFunc("POST "+hubapi.PathRenew, s.handleRenew)
	strict := base.Clone()
	strict.ClientAuth, strict.ClientCAs = tls.RequireAndVerifyClientCert, s.authority.Pool()
	strict.GetConfigForClient = func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
		config := strict.Clone()
		config.VerifyConnection = func(state tls.ConnectionState) error { return s.admitConnection(hello.Conn, state) }
		return config, nil
	}

	servers := []*http.Server{s.server(reports)}
	listeners := []net.Listener{tls.NewListener(s.report, strict)}
	if s.enroll != nil {
		enroll := http.NewServeMux()
		enroll.HandleFunc("POST "+hubapi.PathEnroll, s.handleEnroll)
		servers = append(servers, s.server(enroll))
		listeners = append(listeners, tls.NewListener(s.enroll, base))
	}
	failed := make(chan error, len(servers))
	for i, server := range servers {
		go func() { failed <- server.Serve(listeners[i]) }()
	}
	background, stop := context.WithCancel(ctx)
	defer stop()
	go s.audit.run(background, s.now)
	var err error
	select {
	case <-ctx.Done():
	case err = <-failed:
	}
	grace, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	for _, server := range servers {
		if server.Shutdown(grace) != nil {
			server.Close()
		}
	}
	s.audit.flush(s.now(), true)
	return err
}

// admitConnection runs at the end of a handshake with a valid certificate.
func (s *Server) admitConnection(conn net.Conn, state tls.ConnectionState) error {
	id, _ := pki.NodeID(state.PeerCertificates[0])
	if !s.connections.take(id) {
		s.audit.refuse(model.AuditEntry{Time: s.now(), Action: ActionConnect, Actor: "node:" + id, NodeID: id, Remote: remoteHost(conn.RemoteAddr().String()), Reason: "too_many_connections"})
		return errors.New("this device has too many open connections")
	}
	conn.(*limitConn).onClose(func() { s.connections.release(id) })
	return nil
}

func (s *Server) server(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      40 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    8 << 10,
		ErrorLog:          log.New(handshakeLog{s}, "", 0),
		// HTTP/1.1 is enough for small, infrequent requests.
		TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){},
	}
}

// certificate renews the hub's own certificate in memory. Devices trust the
// authority, so a new one needs no action from them.
func (s *Server) certificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	s.certMu.Lock()
	defer s.certMu.Unlock()
	now := s.now()
	if s.cert != nil && now.Before(s.cert.Leaf.NotAfter.Add(-pki.ServerLifetime/3)) && now.After(s.cert.Leaf.NotBefore) {
		return s.cert, nil
	}
	hosts := append([]string{"localhost", "127.0.0.1", "::1"}, s.config.Hosts...)
	cert, err := s.authority.IssueServer(hosts, now)
	if err != nil {
		return nil, err
	}
	s.cert = &cert
	return s.cert, nil
}

// handshakeLog turns refused device certificates into audit entries. Aborted
// connections and port scans are ignored.
type handshakeLog struct{ s *Server }

func (h handshakeLog) Write(p []byte) (int, error) {
	message := string(p)
	rest, ok := strings.CutPrefix(message, "http: TLS handshake error from ")
	if !ok {
		h.s.log("%s", strings.TrimSpace(message))
		return len(p), nil
	}
	reason := ""
	switch {
	case strings.Contains(rest, "didn't provide a certificate"):
		reason = "no_certificate"
	case strings.Contains(rest, "unknown authority"):
		reason = "unknown_authority"
	case strings.Contains(rest, "expired"):
		reason = "certificate_expired"
	}
	if reason != "" {
		address, _, _ := strings.Cut(rest, ": ")
		h.s.audit.refuse(model.AuditEntry{Time: h.s.now(), Action: ActionConnect, Actor: "unknown", Remote: remoteHost(address), Reason: reason})
	}
	return len(p), nil
}

// sourceKey groups the addresses that one IPv6 host can choose freely.
func sourceKey(host string) string {
	address, err := netip.ParseAddr(host)
	if err != nil || address.Unmap().Is4() {
		return host
	}
	network, _ := address.WithZone("").Prefix(64)
	return network.String()
}

func remoteHost(address string) string {
	if host, _, err := net.SplitHostPort(address); err == nil {
		return host
	}
	return address
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func replyError(w http.ResponseWriter, status int, code, message string) {
	reply(w, status, hubapi.ErrorResponse{Protocol: hubapi.Protocol, Code: code, Message: message})
}

func replyLimited(w http.ResponseWriter, wait time.Duration) {
	// A device that has to wait must not occupy a connection meanwhile.
	w.Header().Set("Connection", "close")
	w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
	replyError(w, http.StatusTooManyRequests, hubapi.CodeLimited, "too many requests")
}

// readRequest decodes a limited body and answers for the caller on failure.
func readRequest(w http.ResponseWriter, r *http.Request, limit int64, into any) (int, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			replyError(w, http.StatusRequestEntityTooLarge, hubapi.CodeInvalid, "request is too large")
		} else {
			// The connection stalled or broke. The contents may be fine.
			w.Header().Set("Connection", "close")
			replyError(w, http.StatusRequestTimeout, hubapi.CodeIncomplete, "request body did not arrive completely")
		}
		return len(data), false
	}
	var version struct {
		Protocol int `json:"protocol"`
	}
	if json.Unmarshal(data, &version) != nil {
		replyError(w, http.StatusBadRequest, hubapi.CodeInvalid, "request is not valid JSON")
		return len(data), false
	}
	if version.Protocol != hubapi.Protocol {
		replyError(w, http.StatusBadRequest, hubapi.CodeProtocol, fmt.Sprintf("this hub speaks protocol %d", hubapi.Protocol))
		return len(data), false
	}
	if json.Unmarshal(data, into) != nil {
		replyError(w, http.StatusBadRequest, hubapi.CodeInvalid, "request has wrong field types")
		return len(data), false
	}
	return len(data), true
}
