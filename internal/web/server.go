// Package web serves a read-only dashboard of a hub: a JSON API below /api/v1
// and the static files of the user interface.
package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"nuntius/internal/core/model"
)

const (
	DefaultListen = "127.0.0.1:8745"

	shutdownGrace  = 5 * time.Second
	requestTimeout = 20 * time.Second
	// statusReuse lets the requests of one page share one look at the store.
	statusReuse = time.Second
)

type Options struct {
	Listen  string
	Devices Devices
	// History and Incidents may be nil. The dashboard then says so.
	History   History
	Incidents Incidents
	Log       io.Writer
}

type Server struct {
	devices   Devices
	history   History
	incidents Incidents
	log       *log.Logger
	mux       *http.ServeMux
	listener  net.Listener

	statusMu sync.Mutex
	status   []model.HubNodeStatus
	statusAt time.Time
	reuse    time.Duration
}

// New binds the port. It refuses addresses that other machines can reach,
// because there is no sign-in yet.
func New(o Options) (*Server, error) {
	if err := checkListen(o.Listen); err != nil {
		return nil, err
	}
	s := newHandler(o)
	var err error
	s.listener, err = net.Listen("tcp", o.Listen)
	return s, err
}

func newHandler(o Options) *Server {
	if o.Log == nil {
		o.Log = io.Discard
	}
	s := &Server{
		devices: o.Devices, history: o.History, incidents: o.Incidents,
		log: log.New(o.Log, "", log.LstdFlags), mux: http.NewServeMux(), reuse: statusReuse,
	}
	s.routes()
	return s
}

func checkListen(address string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("web address %q: %w", address, err)
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return fmt.Errorf("web address %q has no valid port", address)
	}
	if !isLoopback(host) {
		return fmt.Errorf("the dashboard has no sign-in yet, so it cannot listen on %s; use a loopback address such as %s", address, DefaultListen)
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

func (s *Server) Addr() net.Addr { return s.listener.Addr() }

// Run serves until ctx ends, then lets running requests finish.
func (s *Server) Run(ctx context.Context) error {
	server := &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      requestTimeout + 10*time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          s.log,
	}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(s.listener) }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	grace, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if server.Shutdown(grace) != nil {
		server.Close()
	}
	return nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", contentPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	if err := authorize(r); err != nil {
		replyError(w, err)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		replyError(w, &apiError{http.StatusMethodNotAllowed, "method_not_allowed", "this interface is read-only"})
		return
	}
	s.mux.ServeHTTP(w, r)
}

const contentPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// authorize is the only place that decides who may read. Being on this machine
// is the only condition so far; a sign-in belongs here.
//
// A web page can point its own domain at 127.0.0.1 and then read answers as its
// own. Such requests still carry that domain in the Host header.
func authorize(r *http.Request) *apiError {
	host := r.Host
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	} else if n := len(host); n > 2 && host[0] == '[' && host[n-1] == ']' {
		host = host[1 : n-1]
	}
	if !isLoopback(host) {
		return &apiError{http.StatusForbidden, "forbidden_host", "open the dashboard as localhost or 127.0.0.1"}
	}
	// Browsers name the origin of a request. Other pages cannot read the answer
	// but could still keep the hub busy. Following a link is allowed.
	site := r.Header.Get("Sec-Fetch-Site")
	if site != "" && site != "same-origin" && site != "none" && (isAPI(r.URL.Path) || r.Header.Get("Sec-Fetch-Mode") != "navigate") {
		return &apiError{http.StatusForbidden, "forbidden_origin", "requests from other pages are refused"}
	}
	return nil
}

// statusOf returns the state of all devices, at most statusReuse old.
func (s *Server) statusOf(ctx context.Context) ([]model.HubNodeStatus, error) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()
	if s.status != nil && time.Since(s.statusAt) < s.reuse {
		return s.status, nil
	}
	status, err := s.devices.Devices(ctx)
	if err != nil {
		return nil, err
	}
	s.status, s.statusAt = status, time.Now()
	return status, nil
}

func (s *Server) logFailure(err error) {
	if !errors.Is(err, context.Canceled) {
		s.log.Printf("dashboard: %v", err)
	}
}
