package tray

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/wow-look-at-my/beacon/internal/alert"
	"github.com/wow-look-at-my/beacon/internal/notify"
)

func answerOf(t *testing.T, r *rig, id string) string {
	t.Helper()
	var got string
	require.Eventually(t, func() bool {
		st, err := r.c.State(context.Background())
		if err != nil {
			return false
		}
		for _, a := range st.Alerts {
			if a.ID == id && a.State == alert.Resolved {
				got = a.Answer
				return true
			}
		}
		return false
	}, 5*time.Second, 10*time.Millisecond)
	return got
}

func TestTrayMenuAnswersAQuestion(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	a, err := r.c.Emit(ctx, alert.EmitSpec{Key: "q", Title: "allow it?", Severity: alert.Page, Choices: []string{"Allow", "Deny"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return r.ui.find("Deny") != nil }, 5*time.Second, 10*time.Millisecond)
	require.NotNil(t, r.ui.find("Allow"))

	r.ui.find("Deny").OnClick()
	assert.Equal(t, "Deny", answerOf(t, r, a.ID))
	require.Eventually(t, func() bool { _, n := r.n.counts(); return n == 1 }, 5*time.Second, 10*time.Millisecond, "an answer retracts the notification")
	require.Eventually(t, func() bool { return r.ui.find("Deny") == nil }, 5*time.Second, 10*time.Millisecond)
}

func TestTrayNotificationButtonAnswersAQuestion(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	a, err := r.c.Emit(ctx, alert.EmitSpec{Key: "q", Title: "allow it?", Severity: alert.Page, Choices: []string{"Allow", "Deny"}})
	require.NoError(t, err)
	require.Eventually(t, func() bool { s, _ := r.n.counts(); return s == 1 }, 5*time.Second, 10*time.Millisecond)

	r.n.actions <- notify.Action{AlertID: a.ID, Name: notify.ChoicePrefix + "Allow"}
	assert.Equal(t, "Allow", answerOf(t, r, a.ID))
}
