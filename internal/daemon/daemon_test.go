package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/client"
	"github.com/wow-look-at-my/beacon/internal/server"
)

type fixture struct {
	dir    string
	sock   string
	cfg    string
	addr   string
	token  string
	d      *Daemon
	cancel context.CancelFunc
	done   chan error
}

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	l.Close()
	return addr
}

func start(t *testing.T, monitor string) *fixture {
	dir, err := os.MkdirTemp("", "bcn")
	require.NoError(t, err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &fixture{dir: dir, sock: "bcn-" + filepath.Base(dir), cfg: filepath.Join(dir, "monitor.xml"), addr: freePort(t), token: "secret"}
	if monitor != "" {
		require.NoError(t, os.WriteFile(f.cfg, []byte(monitor), 0o600))
	}
	f.run(t)
	return f
}

func (f *fixture) run(t *testing.T) {
	d, err := New(Options{ConfigPath: f.cfg, StatePath: filepath.Join(f.dir, "state", "s.db"), IPCName: f.sock, Listen: f.addr, Token: f.token, Tick: 20 * time.Millisecond})
	require.NoError(t, err)
	f.d = d
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	f.done = make(chan error, 1)
	go func() { f.done <- d.Run(ctx) }()
	c := f.local(t)
	require.Eventually(t, func() bool { _, err := c.State(context.Background()); return err == nil }, 5*time.Second, 10*time.Millisecond)
	t.Cleanup(f.stop)
}

func (f *fixture) stop() {
	if f.cancel == nil {
		return
	}
	f.cancel()
	<-f.done
	f.cancel = nil
}

func (f *fixture) local(t *testing.T) *client.Client {
	c, err := client.New("ipc:"+f.sock, "")
	require.NoError(t, err)
	return c
}

func (f *fixture) remote(t *testing.T) *client.Client {
	c, err := client.New("http://"+f.addr, f.token)
	require.NoError(t, err)
	return c
}

func TestEndToEnd(t *testing.T) {
	f := start(t, "")
	ctx := context.Background()
	c := f.local(t)

	remote, err := client.New("http://"+f.addr, f.token)
	require.NoError(t, err)

	var mu sync.Mutex
	var got []string
	evCtx, evCancel := context.WithCancel(ctx)
	defer evCancel()
	go remote.Events(evCtx, func(name string, data []byte) {
		mu.Lock()
		got = append(got, name)
		mu.Unlock()
	})
	require.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(got) > 0 }, 5*time.Second, 10*time.Millisecond)

	a, err := c.Emit(ctx, alert.EmitSpec{Source: "backup", Key: "nightly", Title: "backup failed", Severity: alert.Page})
	require.NoError(t, err)
	assert.Equal(t, alert.Firing, a.State)

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) >= 3
	}, 5*time.Second, 10*time.Millisecond)
	mu.Lock()
	assert.Equal(t, []string{"snapshot", "update", "notify"}, got[:3], "a remote client sees the pop")
	mu.Unlock()

	a, err = remote.Ack(ctx, "nightly")
	require.NoError(t, err)
	assert.Equal(t, alert.Acked, a.State)

	st, err := c.State(ctx)
	require.NoError(t, err)
	require.Len(t, st.Alerts, 1)
	assert.Equal(t, alert.Acked, st.Alerts[0].State, "an ack on one machine is the state for all")

	a, err = c.Silence(ctx, "backup", "1h")
	require.NoError(t, err)
	assert.False(t, a.SilencedUntil.IsZero())
	a, err = c.Unsilence(ctx, "backup")
	require.NoError(t, err)
	assert.True(t, a.SilencedUntil.IsZero())
	_, err = c.Silence(ctx, "backup", "soon")
	require.ErrorContains(t, err, "positive duration")

	st, err = c.Pause(ctx, "1h")
	require.NoError(t, err)
	assert.False(t, st.PausedUntil.IsZero())
	st, err = c.Pause(ctx, "0")
	require.NoError(t, err)
	assert.True(t, st.PausedUntil.IsZero())
	_, err = c.Pause(ctx, "-1h")
	require.Error(t, err)

	a, err = c.Resolve(ctx, "backup/event/nightly")
	require.NoError(t, err)
	assert.Equal(t, alert.Resolved, a.State)
	_, err = c.Ack(ctx, "nightly")
	var ce *client.Error
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, http.StatusNotFound, ce.Status)

	_, err = c.Emit(ctx, alert.EmitSpec{Key: "a1", Title: "x", Severity: alert.Badge})
	require.NoError(t, err)
	_, err = c.Emit(ctx, alert.EmitSpec{Key: "a2", Title: "x", Severity: alert.Badge})
	require.NoError(t, err)
	_, err = c.Ack(ctx, "emit/event/a")
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, http.StatusConflict, ce.Status)
	_, err = c.Emit(ctx, alert.EmitSpec{Title: "x"})
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, http.StatusBadRequest, ce.Status)

	hist, err := c.History(ctx, "nightly", 100)
	require.NoError(t, err)
	assert.NotEmpty(t, hist)
	for _, ev := range hist {
		assert.Equal(t, "backup/event/nightly", ev.Alert.ID)
	}

	checks, err := c.Checks(ctx)
	require.NoError(t, err)
	assert.Empty(t, checks)

	bad, err := client.New("http://"+f.addr, "wrong")
	require.NoError(t, err)
	_, err = bad.State(ctx)
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, http.StatusUnauthorized, ce.Status)
}

func TestChecksReloadAndRestart(t *testing.T) {
	f := start(t, `<monitor><check name="c" run="echo '[&quot;k1&quot;]'" every="1s"><alert key="{{ . }}" severity="page"><title>t <value expr="{{ . }}"/></title></alert></check></monitor>`)
	ctx := context.Background()
	c := f.local(t)
	require.Eventually(t, func() bool {
		st, err := c.State(ctx)
		return err == nil && len(st.Alerts) == 1
	}, 5*time.Second, 20*time.Millisecond)
	_, err := c.Ack(ctx, "k1")
	require.NoError(t, err)
	checks, err := c.Checks(ctx)
	require.NoError(t, err)
	require.Len(t, checks, 1)
	assert.Equal(t, "c", checks[0].Name)

	require.NoError(t, os.WriteFile(f.cfg, []byte(`<monitor><bad/></monitor>`), 0o600))
	err = c.Reload(ctx)
	require.ErrorContains(t, err, "unknown element")

	require.NoError(t, os.WriteFile(f.cfg, []byte(`<monitor/>`), 0o600))
	require.NoError(t, c.Reload(ctx))
	st, err := c.State(ctx)
	require.NoError(t, err)
	assert.Equal(t, alert.Resolved, st.Alerts[0].State, "a removed rule resolves its alerts")

	f.stop()
	f.run(t)
	st, err = c.State(ctx)
	require.NoError(t, err)
	require.Len(t, st.Alerts, 1, "state survives a restart")
	assert.Equal(t, alert.Resolved, st.Alerts[0].State)
}

// saw reads event names until want comes. It reports false after wait.
func saw(names <-chan string, want string, wait time.Duration) bool {
	timeout := time.After(wait)
	for {
		select {
		case n := <-names:
			if n == want {
				return true
			}
		case <-timeout:
			return false
		}
	}
}

// The exec of a real upgrade is in dats/fixtures/upgrade.sh. Here a second
// daemon on the same names takes the place of the exec. f.run registers its
// cleanup on t, so this test has no subtests.
func TestEventsFollowARestartInPlace(t *testing.T) {
	f := start(t, "")
	for i, c := range []*client.Client{f.local(t), f.remote(t)} {
		ctx, cancel := context.WithCancel(context.Background())
		names := make(chan string, 256)
		ended := make(chan error, 1)
		go func() { ended <- c.Events(ctx, func(n string, _ []byte) { names <- n }) }()
		require.True(t, saw(names, "snapshot", 10*time.Second))

		f.d.Hub.Close(server.Message{Name: server.EventRestart})
		f.stop()
		f.run(t)
		// A snapshot can come from the daemon as it stops.
		followed := false
		for n := 0; n < 50 && !followed; n++ {
			_, err := c.Emit(ctx, alert.EmitSpec{Key: fmt.Sprintf("after-%d-%d", i, n), Title: "after the restart", Severity: alert.Banner})
			require.NoError(t, err)
			followed = saw(names, string(alert.EvNotify), 200*time.Millisecond)
		}
		require.True(t, followed, "%s: the stream did not reach the new daemon", c.Name)
		select {
		case err := <-ended:
			require.FailNow(t, "Events returned at a restart in place", "%s: %v", c.Name, err)
		default:
		}
		cancel()
	}
}

func TestSecondDaemonRefused(t *testing.T) {
	f := start(t, "")
	_, err := ListenLocal(f.sock)
	require.ErrorContains(t, err, "another daemon")

	f.stop()
	l, err := ListenLocal(f.sock)
	require.NoError(t, err, "the name is free again when the daemon is gone")
	l.Close()
	_, err = ListenLocal("bad/name")
	require.Error(t, err)
}

func TestOptionErrors(t *testing.T) {
	dir := t.TempDir()
	_, err := New(Options{StatePath: filepath.Join(dir, "s.db"), Listen: ":0"})
	require.ErrorContains(t, err, "needs a token")
	_, err = New(Options{StatePath: filepath.Join(dir, "s.db"), TLSCert: "x"})
	require.ErrorContains(t, err, "go together")
}

func TestToken(t *testing.T) {
	p := filepath.Join(t.TempDir(), "sub", "token")
	tok, created, err := LoadOrCreateToken(p)
	require.NoError(t, err)
	assert.True(t, created)
	assert.Len(t, tok, 64)
	info, err := os.Stat(p)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	again, created, err := LoadOrCreateToken(p)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, tok, again)
	require.NoError(t, os.WriteFile(p, []byte("\n"), 0o600))
	_, _, err = LoadOrCreateToken(p)
	require.ErrorContains(t, err, "empty")
}

func TestClientAddresses(t *testing.T) {
	_, err := client.New("http://host:1", "")
	require.ErrorContains(t, err, "token is required")
	_, err = client.New("ftp://host", "")
	require.ErrorContains(t, err, "want ipc:")
	_, err = client.New("ipc:", "")
	require.ErrorContains(t, err, "want ipc:")
	_, err = client.New("/tmp/x.sock", "")
	require.ErrorContains(t, err, "want ipc:")
	c, err := client.New(fmt.Sprintf("ipc:bcn-nobody-%d", os.Getpid()), "")
	require.NoError(t, err)
	assert.Equal(t, "local", c.Name)
	start := time.Now()
	_, err = c.State(context.Background())
	require.ErrorContains(t, err, "no daemon answers", "a command with no daemon fails; it does not hang")
	assert.Less(t, time.Since(start), 3*client.DialTimeout)
}

func TestEventDecoding(t *testing.T) {
	f := start(t, "")
	c := f.local(t)
	ctx, cancel := context.WithCancel(context.Background())
	snap := make(chan json.RawMessage, 1)
	errc := make(chan error, 1)
	go func() {
		errc <- c.Events(ctx, func(name string, data []byte) {
			if name == "snapshot" {
				snap <- data
			}
		})
	}()
	var raw json.RawMessage
	select {
	case raw = <-snap:
	case <-time.After(5 * time.Second):
		t.Fatal("no snapshot")
	}
	var st struct {
		Alerts []alert.Alert `json:"alerts"`
	}
	require.NoError(t, json.Unmarshal(raw, &st))
	cancel()
	require.ErrorIs(t, <-errc, context.Canceled)
}
