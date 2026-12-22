package web

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"nuntius/internal/storage/daylog"
)

type apiError struct {
	status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Message }

func invalid(message string) error {
	return &apiError{http.StatusBadRequest, "invalid_request", message}
}

var errNotFound = &apiError{http.StatusNotFound, "not_found", "there is nothing at this address"}

func isAPI(path string) bool { return strings.HasPrefix(path, "/api/") }

// api wraps a handler that only reads. params lists the accepted query
// parameters: a misspelled filter must not silently return everything.
func (s *Server) api(params []string, handle func(ctx context.Context, r *http.Request, q query) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
		defer cancel()
		q, err := parseQuery(r.URL.RawQuery, params)
		var body any
		if err == nil {
			body, err = handle(ctx, r, q)
		}
		var data []byte
		if err == nil {
			data, err = json.Marshal(body)
		}
		if err == nil {
			replyTagged(w, r, "application/json", data)
			return
		}
		var failure *apiError
		if !errors.As(err, &failure) {
			// Storage errors can contain local paths, so only the log gets them.
			s.logFailure(err)
			failure = &apiError{http.StatusServiceUnavailable, "unavailable", "hub storage is unavailable"}
		}
		replyError(w, failure)
	}
}

func replyError(w http.ResponseWriter, failure *apiError) {
	data, _ := json.Marshal(failure)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(failure.status)
	_, _ = w.Write(data)
}

// replyTagged answers 304 without a body when the client has the same data.
func replyTagged(w http.ResponseWriter, r *http.Request, contentType string, data []byte) {
	sum := sha256.Sum256(data)
	tag := `"` + base64.RawURLEncoding.EncodeToString(sum[:12]) + `"`
	w.Header().Set("ETag", tag)
	if slices.Contains(strings.Split(strings.ReplaceAll(r.Header.Get("If-None-Match"), " ", ""), ","), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	_, _ = w.Write(data)
}

type query map[string]string

func parseQuery(raw string, allowed []string) (query, error) {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return nil, invalid("the query is malformed")
	}
	q := query{}
	for name, all := range values {
		if !slices.Contains(allowed, name) {
			return nil, invalid("unknown parameter " + strconv.Quote(name))
		}
		if len(all) != 1 {
			return nil, invalid(name + " was given twice")
		}
		q[name] = all[0]
	}
	return q, nil
}

// timeRange reads from (included) and to (excluded).
func (q query) timeRange(longest time.Duration) (daylog.Range, error) {
	var r daylog.Range
	for name, into := range map[string]*time.Time{"from": &r.From, "to": &r.To} {
		t, err := time.Parse(time.RFC3339, q[name])
		if err != nil {
			return r, invalid(name + " must be a time such as 2026-01-02T15:04:05Z")
		}
		*into = t.UTC()
	}
	if !r.From.Before(r.To) {
		return r, invalid("from must be before to")
	}
	if r.To.Sub(r.From) > longest {
		return r, invalid("the range is longer than " + strconv.Itoa(int(longest/time.Hour)) + " hours")
	}
	return r, nil
}

func (q query) limit(fallback, highest int) (int, error) {
	raw, ok := q["limit"]
	if !ok {
		return fallback, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > highest {
		return 0, invalid("limit must be between 1 and " + strconv.Itoa(highest))
	}
	return n, nil
}
