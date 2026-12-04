package notify

import (
	"bufio"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
)

type notifyCall struct {
	replaces uint32
	summary  string
	body     string
	actions  []string
	hints    map[string]dbus.Variant
	timeout  int32
}

// fakeServer is a notification server on a private session bus.
type fakeServer struct {
	conn *dbus.Conn
	caps []string

	mu     sync.Mutex
	calls  []notifyCall
	closed []uint32
	next   uint32
}

func (f *fakeServer) GetCapabilities() ([]string, *dbus.Error) { return f.caps, nil }

func (f *fakeServer) Notify(_ string, replaces uint32, _, summary, body string, actions []string, hints map[string]dbus.Variant, timeout int32) (uint32, *dbus.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, notifyCall{replaces, summary, body, actions, hints, timeout})
	if replaces != 0 {
		return replaces, nil
	}
	f.next++
	return f.next, nil
}

func (f *fakeServer) CloseNotification(id uint32) *dbus.Error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = append(f.closed, id)
	return nil
}

func (f *fakeServer) emit(name string, args ...any) error {
	return f.conn.Emit(dbusPath, dbusIface+"."+name, args...)
}

// privateBus starts a dbus-daemon for the test and points the session bus
// address at it.
func privateBus(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("D-Bus is the Linux backend; the macOS backend has its own tests")
	}
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1")
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start(), "these tests need dbus-daemon")
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	require.NoError(t, err)
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(addr))
}

func startServer(t *testing.T, caps ...string) *fakeServer {
	conn, err := dbus.ConnectSessionBus()
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	f := &fakeServer{conn: conn, caps: caps}
	require.NoError(t, conn.Export(f, dbusPath, dbusIface))
	reply, err := conn.RequestName(dbusName, dbus.NameFlagDoNotQueue)
	require.NoError(t, err)
	require.Equal(t, dbus.RequestNameReplyPrimaryOwner, reply)
	return f
}

func TestDBusShowRetractActions(t *testing.T) {
	privateBus(t)
	srv := startServer(t, "actions", "body-markup")
	n, err := New(KindSystem)
	require.NoError(t, err)
	defer n.Close()
	assert.Equal(t, "freedesktop notifications over D-Bus", n.Describe())

	page := alert.Alert{ID: "disk/full/sda", Title: "disk full", Body: "a < b", URL: "https://x", Severity: alert.Page}
	require.NoError(t, n.Show(page))
	srv.mu.Lock()
	require.Len(t, srv.calls, 1)
	c := srv.calls[0]
	srv.mu.Unlock()
	assert.Equal(t, "disk full", c.summary)
	assert.Equal(t, "a &lt; b", c.body, "the body is escaped for a markup server")
	assert.Equal(t, urgencyCritical, c.hints["urgency"].Value())
	assert.Equal(t, AppName, c.hints["desktop-entry"].Value())
	assert.Equal(t, int32(0), c.timeout, "a page never times out")
	assert.Equal(t, []string{ActionDefault, "Open", ActionOpen, "Open link", ActionAck, "Ack"}, c.actions)

	require.NoError(t, n.Show(page))
	srv.mu.Lock()
	assert.Equal(t, uint32(1), srv.calls[1].replaces, "a second pop replaces the first")
	srv.mu.Unlock()

	require.NoError(t, srv.emit("ActionInvoked", uint32(1), ActionAck))
	select {
	case a := <-n.Actions():
		assert.Equal(t, Action{AlertID: "disk/full/sda", Name: ActionAck}, a)
	case <-time.After(5 * time.Second):
		t.Fatal("no action arrived")
	}

	require.NoError(t, n.Retract("disk/full/sda"))
	srv.mu.Lock()
	assert.Equal(t, []uint32{1}, srv.closed)
	srv.mu.Unlock()
	require.NoError(t, n.Retract("disk/full/sda"), "a second retract does nothing")

	banner := alert.Alert{ID: "b", Title: "b", Severity: alert.Banner}
	require.NoError(t, n.Show(banner))
	require.NoError(t, srv.emit("NotificationClosed", uint32(2), uint32(2)))
	require.Eventually(t, func() bool {
		d := n.(*dbusNotifier)
		d.mu.Lock()
		defer d.mu.Unlock()
		return len(d.byAlert) == 0
	}, 5*time.Second, 10*time.Millisecond, "a notification the user closed is forgotten")
	srv.mu.Lock()
	last := srv.calls[len(srv.calls)-1]
	srv.mu.Unlock()
	assert.Equal(t, urgencyNormal, last.hints["urgency"].Value())
	assert.Equal(t, int32(-1), last.timeout)
	assert.Equal(t, urgencyLow, urgency(alert.Badge))
}

func TestDBusServerWithoutActions(t *testing.T) {
	privateBus(t)
	startServer(t)
	n, err := New(KindSystem)
	require.NoError(t, err)
	defer n.Close()
	assert.Contains(t, n.Describe(), "no buttons")
	require.NoError(t, n.Show(alert.Alert{ID: "x", Title: "x <b>", Body: "<b>", Severity: alert.Banner}))
}

func TestDBusNoServer(t *testing.T) {
	privateBus(t)
	_, err := New(KindSystem)
	require.ErrorContains(t, err, "no notification server")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent/bus")
	_, err = New(KindSystem)
	require.ErrorContains(t, err, "session bus")
}
