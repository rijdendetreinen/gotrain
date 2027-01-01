package stores

import (
	"testing"
	"time"
)

func TestStatusFromHistory(t *testing.T) {
	now := time.Date(2027, 1, 4, 12, 0, 0, 0, time.Local)
	ago := func(duration time.Duration) time.Time { return now.Add(-duration) }

	tests := []struct {
		name     string
		history  History
		expected string
	}{
		{"nothing received", History{}, StatusUnknown},
		{"replaying", History{Since: ago(4 * time.Hour), Until: ago(2 * time.Hour)}, StatusRecovering},
		{"complete", History{Since: ago(70 * time.Minute), Until: ago(time.Second), CaughtUp: true}, StatusUp},
		{"quiet period", History{Since: ago(4 * time.Hour), Until: ago(40 * time.Second), CaughtUp: true}, StatusUp},
		{"recent gap", History{Since: ago(69 * time.Minute), Until: ago(time.Second), CaughtUp: true}, StatusRecovering},
		{"bridge or NATS down", History{Since: ago(4 * time.Hour), Until: ago(3 * time.Minute), CaughtUp: true}, StatusDown},
		{"no heartbeats", History{CaughtUp: true}, StatusDown},
		{"upstream down", History{Since: ago(time.Second), Until: ago(time.Second), CaughtUp: true, Insufficient: true}, StatusDown},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := Store{Status: StatusUnknown}
			store.DowntimeDetection.RecoveryTime = 70
			store.SetHistory(test.history)
			store.updateStatus(now)

			if store.Status != test.expected {
				t.Errorf("Wrong status: expected %s, but got %s", test.expected, store.Status)
			}
		})
	}
}
