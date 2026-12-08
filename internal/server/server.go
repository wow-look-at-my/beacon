// Package server is the daemon's HTTP API. The same handler serves the unix
// socket, which needs no token, and a TCP listener, which does.
package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/runner"
	"github.com/wow-look-at-my/beacon/internal/store"
)

// PauseKey is the store key of the notification pause.
const PauseKey = "paused_until"

// Heartbeat is the interval of the keep-alive comment on the event stream.
const Heartbeat = 15 * time.Second

// Server holds what the API reads and changes.
type Server struct {
	Eng    *alert.Engine
	Store  *store.Store
	Runner *runner.Runner
	Hub    *Hub
	Reload func() error
	Now    func() time.Time
}

// State is the body of GET /v1/alerts and of the snapshot event.
type State struct {
	Alerts      []alert.Alert `json:"alerts"`
	PausedUntil time.Time     `json:"paused_until,omitzero"`
}

// Target names an alert by ID, prefix or substring.
type Target struct {
	ID string `json:"id"`
}

// SilenceReq is the body of POST /v1/silence.
type SilenceReq struct {
	ID  string `json:"id"`
	For string `json:"for"`
}

// AnswerReq is the body of POST /v1/answer.
type AnswerReq struct {
	ID     string `json:"id"`
	Choice string `json:"choice"`
}

// PauseReq is the body of POST /v1/pause. An empty or zero For resumes.
type PauseReq struct {
	For string `json:"for"`
}

// Handler returns the API. A non-empty token makes every request carry it
// as a bearer token.
func (s *Server) Handler(token string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/alerts", s.alerts)
	mux.HandleFunc("GET /v1/events", s.events)
	mux.HandleFunc("GET /v1/checks", s.checks)
	mux.HandleFunc("GET /v1/history", s.history)
	mux.HandleFunc("POST /v1/emit", s.emit)
	mux.HandleFunc("POST /v1/ack", s.target(s.Eng.Ack))
	mux.HandleFunc("POST /v1/resolve", s.target(s.Eng.Resolve))
	mux.HandleFunc("POST /v1/unsilence", s.target(s.Eng.Unsilence))
	mux.HandleFunc("POST /v1/silence", s.silence)
	mux.HandleFunc("POST /v1/answer", s.answer)
	mux.HandleFunc("POST /v1/pause", s.pause)
	mux.HandleFunc("POST /v1/reload", s.reload)
	if token == "" {
		return mux
	}
	want := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			writeErr(w, http.StatusUnauthorized, errors.New("missing or wrong bearer token"))
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("write response", "err", err)
	}
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("request body: %w", err)
	}
	return nil
}

func errCode(err error) int {
	switch {
	case errors.Is(err, alert.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, alert.ErrAmbiguous):
		return http.StatusConflict
	}
	return http.StatusBadRequest
}

func (s *Server) state() State {
	now := s.Now()
	return State{Alerts: s.Eng.Snapshot(), PausedUntil: s.Eng.PausedUntil(now)}
}

func (s *Server) alerts(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.state())
}

func (s *Server) checks(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Runner.Statuses())
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("limit=%q: want a whole number of at least 1", v))
			return
		}
		limit = n
	}
	evs, err := s.Store.History(r.URL.Query().Get("id"), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	if evs == nil {
		evs = []alert.Event{}
	}
	writeJSON(w, http.StatusOK, evs)
}

func (s *Server) emit(w http.ResponseWriter, r *http.Request) {
	var spec alert.EmitSpec
	if err := readJSON(r, &spec); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	a, err := s.Eng.Emit(spec, s.Now())
	if err != nil {
		writeErr(w, errCode(err), err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) target(op func(string, time.Time) (alert.Alert, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var t Target
		if err := readJSON(r, &t); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		id, err := s.Eng.Find(t.ID)
		if err != nil {
			writeErr(w, errCode(err), err)
			return
		}
		a, err := op(id, s.Now())
		if err != nil {
			writeErr(w, errCode(err), err)
			return
		}
		writeJSON(w, http.StatusOK, a)
	}
}

func (s *Server) silence(w http.ResponseWriter, r *http.Request) {
	var req SilenceReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	d, err := time.ParseDuration(req.For)
	if err != nil || d <= 0 {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("for=%q: want a positive duration such as 1h", req.For))
		return
	}
	id, err := s.Eng.Find(req.ID)
	if err != nil {
		writeErr(w, errCode(err), err)
		return
	}
	now := s.Now()
	a, err := s.Eng.Silence(id, now.Add(d), now)
	if err != nil {
		writeErr(w, errCode(err), err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) answer(w http.ResponseWriter, r *http.Request) {
	var req AnswerReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id, err := s.Eng.Find(req.ID)
	if err != nil {
		writeErr(w, errCode(err), err)
		return
	}
	a, err := s.Eng.Answer(id, req.Choice, s.Now())
	if err != nil {
		writeErr(w, errCode(err), err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (s *Server) pause(w http.ResponseWriter, r *http.Request) {
	var req PauseReq
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	var d time.Duration
	if req.For != "" {
		var err error
		if d, err = time.ParseDuration(req.For); err != nil || d < 0 {
			writeErr(w, http.StatusBadRequest, fmt.Errorf("for=%q: want a duration such as 1h, or 0 to resume", req.For))
			return
		}
	}
	now := s.Now()
	var until time.Time
	if d > 0 {
		until = now.Add(d)
	}
	if err := s.Store.SetTime(PauseKey, until); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	s.Eng.Pause(until, now)
	st := s.state()
	s.Hub.Publish(Message{Name: "pause", Data: map[string]any{"paused_until": st.PausedUntil}})
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) reload(w http.ResponseWriter, _ *http.Request) {
	if err := s.Reload(); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "reloaded"})
}

func writeSSE(w io.Writer, name string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
	return err
}

// events streams a snapshot, then every change. A client that falls behind
// is dropped and reconnects for a fresh snapshot.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, errors.New("streaming is not supported"))
		return
	}
	ch := s.Hub.Subscribe()
	defer s.Hub.Unsubscribe(ch)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	// A client must not send its next request on this connection.
	w.Header().Set("Connection", "close")
	w.WriteHeader(http.StatusOK)
	if err := writeSSE(w, "snapshot", s.state()); err != nil {
		return
	}
	flusher.Flush()
	beat := time.NewTicker(Heartbeat)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-beat.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
		case m, ok := <-ch:
			if !ok {
				return
			}
			if err := writeSSE(w, m.Name, m.Data); err != nil {
				return
			}
		}
		flusher.Flush()
	}
}
