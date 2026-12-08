// Package client talks to a beacon daemon. Over go-ipc shared memory on the
// same machine, or over HTTP(S) with a bearer token from another machine.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/runner"
	"github.com/wow-look-at-my/beacon/internal/server"
	ipc "github.com/wow-look-at-my/go-ipc"
)

// Client is a connection to one daemon.
type Client struct {
	base  string
	token string
	// hc carries the event stream, which has no end, so it has no deadline.
	hc *http.Client
	// reply carries one call whose answer must come back.
	reply *http.Client
	// Name is how the daemon is shown to the user.
	Name string
}

// DialTimeout is how long a local request waits for a daemon to appear.
const DialTimeout = 3 * time.Second

// ReplyTimeout is how long one call waits for the daemon's answer.
const ReplyTimeout = 20 * time.Second

// ErrNoDaemon says that nothing answered on the local IPC name at all.
var ErrNoDaemon = errors.New("no daemon answers")

// New makes a client. server is "ipc:<name>" for a daemon on this machine,
// or an http:// or https:// URL. A TCP server needs the token.
func New(server, token string) (*Client, error) {
	switch {
	case strings.HasPrefix(server, "http://"), strings.HasPrefix(server, "https://"):
		u, err := url.Parse(server)
		if err != nil {
			return nil, fmt.Errorf("server %q: %w", server, err)
		}
		if token == "" {
			return nil, fmt.Errorf("server %s is a TCP address, so a token is required (--token, BEACON_TOKEN, or --token-file)", server)
		}
		return &Client{
			base:  strings.TrimRight(u.String(), "/"),
			token: token,
			Name:  u.Host,
			hc:    &http.Client{},
			reply: &http.Client{Timeout: ReplyTimeout},
		}, nil
	case strings.Contains(server, "://"):
		return nil, fmt.Errorf("server %q: want ipc:<name>, http://host:port or https://host:port", server)
	}
	name, ok := strings.CutPrefix(server, "ipc:")
	if !ok || name == "" {
		return nil, fmt.Errorf("server %q: want ipc:<name>, http://host:port or https://host:port", server)
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, DialTimeout)
		defer cancel()
		c, err := ipc.DialStream(ctx, name)
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, fmt.Errorf("%w on ipc:%s (is `beacon daemon` running?)", ErrNoDaemon, name)
		}
		return c, err
	}}
	// A stream that never answers would block the tray and every command for ever, so the wait for an answer's head is bounded here too.
	tr.ResponseHeaderTimeout = ReplyTimeout
	return &Client{
		base:  "http://beacon",
		Name:  "local",
		hc:    &http.Client{Transport: tr},
		reply: &http.Client{Transport: tr, Timeout: ReplyTimeout},
	}, nil
}

// Error is a non-2xx answer from the daemon.
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("daemon answered %d: %s", e.Status, e.Message) }

func (c *Client) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	return c.requestWith(ctx, c.hc, method, path, body)
}

// requestReply sends one call and waits for its answer. A local stream has
// been seen to carry a request and never answer it. A call that gets no
// answer in ReplyTimeout is sent once more on a new connection. Every call
// sets the state of a named alert, so a second attempt of a lost one changes
// nothing.
func (c *Client) requestReply(ctx context.Context, method, path string, body any) (*http.Response, error) {
	resp, err := c.requestWith(ctx, c.reply, method, path, body)
	if err == nil || ctx.Err() != nil || errors.Is(err, ErrNoDaemon) {
		return resp, err
	}
	slog.Warn("no answer from the daemon in time; sending the request once more", "daemon", c.Name, "err", err)
	return c.requestWith(ctx, c.reply, method, path, body)
}

func (c *Client) requestWith(ctx context.Context, hc *http.Client, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("connect to daemon (%s): %w", c.Name, err)
	}
	if resp.StatusCode/100 != 2 {
		defer resp.Body.Close()
		var e struct {
			Error string `json:"error"`
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if json.Unmarshal(b, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(b))
		}
		return nil, &Error{Status: resp.StatusCode, Message: e.Error}
	}
	return resp, nil
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	resp, err := c.requestReply(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode daemon answer: %w", err)
	}
	return nil
}

// State returns every alert and the pause.
func (c *Client) State(ctx context.Context) (server.State, error) {
	var s server.State
	err := c.do(ctx, http.MethodGet, "/v1/alerts", nil, &s)
	return s, err
}

// Checks returns the status of each source.
func (c *Client) Checks(ctx context.Context) ([]runner.Status, error) {
	var s []runner.Status
	err := c.do(ctx, http.MethodGet, "/v1/checks", nil, &s)
	return s, err
}

// History returns recent events, newest first. id may be empty.
func (c *Client) History(ctx context.Context, id string, limit int) ([]alert.Event, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if id != "" {
		q.Set("id", id)
	}
	var evs []alert.Event
	err := c.do(ctx, http.MethodGet, "/v1/history?"+q.Encode(), nil, &evs)
	return evs, err
}

// Emit pushes an event.
func (c *Client) Emit(ctx context.Context, spec alert.EmitSpec) (alert.Alert, error) {
	var a alert.Alert
	err := c.do(ctx, http.MethodPost, "/v1/emit", spec, &a)
	return a, err
}

func (c *Client) target(ctx context.Context, path, q string) (alert.Alert, error) {
	var a alert.Alert
	err := c.do(ctx, http.MethodPost, path, server.Target{ID: q}, &a)
	return a, err
}

// Ack acks the alert that q names.
func (c *Client) Ack(ctx context.Context, q string) (alert.Alert, error) {
	return c.target(ctx, "/v1/ack", q)
}

// Resolve resolves the alert that q names.
func (c *Client) Resolve(ctx context.Context, q string) (alert.Alert, error) {
	return c.target(ctx, "/v1/resolve", q)
}

// Unsilence ends the silence on the alert that q names.
func (c *Client) Unsilence(ctx context.Context, q string) (alert.Alert, error) {
	return c.target(ctx, "/v1/unsilence", q)
}

// Silence silences the alert that q names for d, such as "1h".
func (c *Client) Silence(ctx context.Context, q, d string) (alert.Alert, error) {
	var a alert.Alert
	err := c.do(ctx, http.MethodPost, "/v1/silence", server.SilenceReq{ID: q, For: d}, &a)
	return a, err
}

// Answer picks a choice on the alert that q names. The alert resolves.
func (c *Client) Answer(ctx context.Context, q, choice string) (alert.Alert, error) {
	var a alert.Alert
	err := c.do(ctx, http.MethodPost, "/v1/answer", server.AnswerReq{ID: q, Choice: choice}, &a)
	return a, err
}

// Pause holds back every pop for d. "0" resumes.
func (c *Client) Pause(ctx context.Context, d string) (server.State, error) {
	var s server.State
	err := c.do(ctx, http.MethodPost, "/v1/pause", server.PauseReq{For: d}, &s)
	return s, err
}

// Reload makes the daemon read its config again.
func (c *Client) Reload(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/reload", struct{}{}, nil)
}

// RestartWait is how long Events follows a daemon that restarts in place.
const RestartWait = 15 * time.Second

// restartPoll is the fixed wait between attempts to reach a daemon that restarts.
const restartPoll = 100 * time.Millisecond

// restartAnswer bounds the wait for the first event of one attempt. A daemon writes its snapshot at once.
const restartAnswer = 5 * time.Second

// Events reads the event stream until ctx ends or the connection drops. fn
// gets each SSE event name and its JSON data. A daemon that restarts in
// place sends server.EventRestart and ends the stream. Events then opens the
// stream on the new process, whose snapshot goes to fn, and does not return.
func (c *Client) Events(ctx context.Context, fn func(name string, data []byte)) error {
	restart := false
	var connected atomic.Bool
	follow := func(name string, data []byte) {
		connected.Store(true)
		if name == server.EventRestart {
			restart = true
			return
		}
		fn(name, data)
	}
	err := c.stream(ctx, follow)
	for restart && ctx.Err() == nil {
		slog.Info("the daemon restarts in place; following it", "daemon", c.Name)
		restart = false
		deadline := time.Now().Add(RestartWait)
		for {
			connected.Store(false)
			attempt, cancel := context.WithCancel(ctx)
			hung := time.AfterFunc(restartAnswer, func() {
				if !connected.Load() {
					cancel()
				}
			})
			err = c.stream(attempt, follow)
			hung.Stop()
			cancel()
			if connected.Load() || ctx.Err() != nil || time.Now().After(deadline) {
				break
			}
			slog.Warn("the restarted daemon did not answer yet; trying again", "daemon", c.Name, "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(restartPoll):
			}
		}
	}
	return err
}

func (c *Client) stream(ctx context.Context, fn func(name string, data []byte)) error {
	resp, err := c.request(ctx, http.MethodGet, "/v1/events", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	var name string
	var data bytes.Buffer
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if name != "" {
				fn(name, bytes.Clone(data.Bytes()))
			}
			name = ""
			data.Reset()
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			name = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return io.ErrUnexpectedEOF
}
