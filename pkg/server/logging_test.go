package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccessLog(t *testing.T) {
	for _, supplied := range []string{"client-123", "invalid request id", ""} {
		t.Run(supplied, func(t *testing.T) {
			var logs bytes.Buffer
			var handlerID string
			log := slog.New(slog.NewJSONHandler(&logs, nil))
			h := accessLog(log, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				handlerID = RequestID(r.Context())
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, "created")
			}))
			r := httptest.NewRequest(http.MethodPost, "/auth/callback?code=private", nil)
			r.Header.Set(RequestIDHeader, supplied)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)

			if handlerID == "" || w.Header().Get(RequestIDHeader) != handlerID {
				t.Fatalf("request ID in handler = %q, response = %q", handlerID, w.Header().Get(RequestIDHeader))
			}
			if validRequestID.MatchString(supplied) != (supplied == handlerID) {
				t.Fatalf("request ID %q from input %q", handlerID, supplied)
			}
			if w.Code != http.StatusCreated || w.Body.String() != "created" {
				t.Fatalf("response = %d %q", w.Code, w.Body)
			}

			var record struct {
				RequestID string   `json:"request_id"`
				Method    string   `json:"method"`
				Path      string   `json:"path"`
				Status    int      `json:"status"`
				Bytes     int      `json:"bytes"`
				Duration  *float64 `json:"duration_ms"`
			}
			if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
				t.Fatal(err)
			}
			if record.RequestID != handlerID || record.Method != http.MethodPost || record.Path != "/auth/callback" ||
				record.Status != http.StatusCreated || record.Bytes != 7 || record.Duration == nil || *record.Duration < 0 ||
				strings.Contains(logs.String(), "private") {
				t.Fatalf("unexpected log %s", &logs)
			}
		})
	}
}

func TestAccessLogPreservesFlushing(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	h := accessLog(log, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Fatal("writer lost http.Flusher support")
		}
		flusher.Flush()
		_, _ = io.WriteString(w, "stream")
	}))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/stream", nil))
	if !w.Flushed || w.Body.String() != "stream" || !strings.Contains(logs.String(), `"status":200`) {
		t.Fatalf("flush = %v, body = %q, log = %s", w.Flushed, w.Body, &logs)
	}
}
