package stores

import (
	"sync"
	"time"
)

// maxHistoryLag is how far the history may run behind before a store is considered down. During quiet periods, a
// bridge only vouches for messages up to 30 seconds ago.
const maxHistoryLag = 2 * time.Minute

// History describes for which period a store has received every message. It is only available when the source is able
// to guarantee this. The store status then depends on the history, instead of the time since the server was started.
type History struct {
	Since        time.Time // Start of the uninterrupted period
	Until        time.Time // End of the uninterrupted period, zero when nothing is known yet
	CaughtUp     bool      // Whether all retained messages have been processed
	Insufficient bool      // Whether the upstream server is sending too few messages
}

type historyState struct {
	sync.Mutex
	enabled bool
	history History
}

func (state *historyState) get() (History, bool) {
	state.Lock()
	defer state.Unlock()

	return state.history, state.enabled
}

// SetHistory updates the period for which the store has received every message
func (store *Store) SetHistory(history History) {
	store.history.Lock()
	defer store.history.Unlock()

	store.history.enabled = true
	store.history.history = history
}

// updateStatusFromHistory updates the store status based on the history
func (store *Store) updateStatusFromHistory(history History, currentTime time.Time) {
	recoveryTime := time.Duration(store.DowntimeDetection.RecoveryTime) * time.Minute
	status := StatusRecovering

	switch {
	case !history.CaughtUp:
		if history.Until.IsZero() {
			status = StatusUnknown
		}
	case history.Until.IsZero() || currentTime.Sub(history.Until) > maxHistoryLag || history.Insufficient:
		status = StatusDown
	case currentTime.Sub(history.Since) >= recoveryTime:
		status = StatusUp
	}

	if store.Status != status {
		store.Status = status
		store.LastStatusChange = currentTime
	}
}
