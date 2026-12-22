package web

import (
	"embed"
	"net/http"
)

// The built user interface is committed, so building Nuntius needs no Node.js.
//
//go:embed dist
var dist embed.FS

// Fixed names keep the committed build easy to compare. The ETag makes
// browsers notice a new version.
var staticFiles = map[string]struct{ file, contentType string }{
	"/{$}":          {"index.html", "text/html; charset=utf-8"},
	"/app.js":       {"app.js", "text/javascript; charset=utf-8"},
	"/app.css":      {"app.css", "text/css; charset=utf-8"},
	"/icon.svg":     {"icon.svg", "image/svg+xml"},
	"/licenses.txt": {"licenses.txt", "text/plain; charset=utf-8"},
}

func static(file, contentType string) http.HandlerFunc {
	data, err := dist.ReadFile("dist/" + file)
	return func(w http.ResponseWriter, r *http.Request) {
		if err != nil {
			replyError(w, errNotFound)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		replyTagged(w, r, contentType, data)
	}
}

func (s *Server) routes() {
	for path, f := range staticFiles {
		s.mux.HandleFunc(path, static(f.file, f.contentType))
	}
	s.mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { replyError(w, errNotFound) })
	s.mux.HandleFunc("/api/v1/hub", s.api(nil, s.getHub))
	s.mux.HandleFunc("/api/v1/devices", s.api(nil, s.getDevices))
	s.mux.HandleFunc("/api/v1/devices/{id}", s.api(nil, s.getDevice))
	s.mux.HandleFunc("/api/v1/devices/{id}/series", s.api([]string{"from", "to"}, s.getSeries))
	s.mux.HandleFunc("/api/v1/devices/{id}/hourly", s.api(append([]string{"from", "to"}, seriesParams...), s.getHourly))
	s.mux.HandleFunc("/api/v1/devices/{id}/measurements", s.api(append([]string{"from", "to", "cursor", "limit"}, seriesParams...), s.getMeasurements))
	s.mux.HandleFunc("/api/v1/incidents", s.api([]string{"from", "to", "device", "state", "cursor", "limit"}, s.getIncidents))
}
