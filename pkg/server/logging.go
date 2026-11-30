package server

import (
	"context"
	"crypto/rand"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"time"
)

const RequestIDHeader = "X-Request-ID"

type requestIDKey struct{}

var validRequestID = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

// ConfigureLogging sets the service-wide logger used by the HTTP server and
// the service's existing slog calls.
func ConfigureLogging(service string) {
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	slog.SetDefault(log.With("service", service))
}

// RequestID returns the ID assigned by the HTTP server, if present.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func accessLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get(RequestIDHeader)
		if !validRequestID.MatchString(id) {
			id = rand.Text()
		}
		w.Header().Set(RequestIDHeader, id)
		r = r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id))

		rec := &responseLog{ResponseWriter: w}
		writer := http.ResponseWriter(rec)
		if _, ok := w.(http.Flusher); ok {
			writer = flushingResponseLog{rec}
		}
		next.ServeHTTP(writer, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		log.InfoContext(r.Context(), "HTTP request",
			"request_id", id,
			"method", r.Method,
			"path", r.URL.EscapedPath(),
			"status", status,
			"bytes", rec.bytes,
			"duration_ms", float64(time.Since(start))/float64(time.Millisecond),
		)
	})
}

type responseLog struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *responseLog) WriteHeader(status int) {
	r.ResponseWriter.WriteHeader(status)
	// Interim responses can precede the final status.
	if r.status == 0 && (status == http.StatusSwitchingProtocols || status >= 200) {
		r.status = status
	}
}

func (r *responseLog) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(p)
	r.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the original writer.
func (r *responseLog) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *responseLog) FlushError() error {
	err := http.NewResponseController(r.ResponseWriter).Flush()
	if err == nil && r.status == 0 {
		r.status = http.StatusOK
	}
	return err
}

// Existing HTTP streaming handlers can still assert http.Flusher when the
// original response writer supported it.
type flushingResponseLog struct{ *responseLog }

func (r flushingResponseLog) Flush() { _ = r.FlushError() }
