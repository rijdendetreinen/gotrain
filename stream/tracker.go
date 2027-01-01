package stream

import (
	"slices"
	"time"
)

// rateWindow is the period over which the message rate is determined. It matches the downtime detection of the stores.
const rateWindow = 10 * time.Minute

// gapTime is how long we wait for other bridges before a gap is considered definitive. Heartbeats are not
// synchronized, and during quiet periods a bridge only vouches for messages up to 30 seconds ago.
const gapTime = 45 * time.Second

// maxPeriods limits the number of periods to remember
const maxPeriods = 100

type period struct {
	since time.Time
	until time.Time
}

// Tracker determines for which period we have seen every message, while reading a stream from some point onwards.
//
// The heartbeats tell when the bridges were connected. Because every heartbeat covers a period, periods of multiple
// bridges can be combined: as long as at least one of them was connected, nothing is missing.
// The tracker also checks whether the upstream server was actually sending messages during that time.
type Tracker struct {
	// MinAverage returns the minimum average number of messages per second at a given time
	MinAverage func(time.Time) float64

	floor    time.Time // We cannot vouch for anything before this time
	periods  []period  // Periods for which we have everything, ordered and without overlap
	lastSeq  uint64
	received []time.Time

	lastInsufficient time.Time
	insufficient     bool
}

// Next must be called for every message in the stream, including heartbeats.
// storedAt is the time at which NATS stored the message.
func (tracker *Tracker) Next(sequence uint64, storedAt time.Time) {
	if tracker.lastSeq == 0 || sequence != tracker.lastSeq+1 {
		// This is where we started, or messages have expired before we were able to read them.
		// Messages are stored after they are received, so we have everything that was received from here on.
		tracker.floor = storedAt
		tracker.periods = nil
		tracker.received = nil
		tracker.insufficient = false
	}

	tracker.lastSeq = sequence
}

// Message registers a data message
func (tracker *Tracker) Message(receivedAt time.Time) {
	tracker.received = append(tracker.received, receivedAt)
}

// Heartbeat registers a heartbeat
func (tracker *Tracker) Heartbeat(heartbeat Heartbeat) {
	added := period{since: heartbeat.Since, until: heartbeat.Until}
	if added.since.Before(tracker.floor) {
		added.since = tracker.floor
	}

	if !added.until.After(added.since) {
		return
	}

	// Merge with all periods which overlap
	tracker.periods = slices.DeleteFunc(tracker.periods, func(existing period) bool {
		if existing.until.Before(added.since) || existing.since.After(added.until) {
			return false
		}
		if existing.since.Before(added.since) {
			added.since = existing.since
		}
		if existing.until.After(added.until) {
			added.until = existing.until
		}
		return true
	})

	tracker.periods = append(tracker.periods, added)
	slices.SortFunc(tracker.periods, func(a, b period) int { return a.since.Compare(b.since) })

	if len(tracker.periods) > maxPeriods {
		tracker.periods = slices.Delete(tracker.periods, 0, len(tracker.periods)-maxPeriods)
	}

	tracker.checkRate()
}

// current returns the most recent period
func (tracker *Tracker) current() period {
	count := len(tracker.periods)

	if count == 0 {
		return period{}
	}

	if count > 1 && tracker.periods[count-1].until.Sub(tracker.periods[count-2].until) <= gapTime {
		// This gap may still be filled by another bridge
		return tracker.periods[count-2]
	}

	return tracker.periods[count-1]
}

// checkRate checks whether enough messages were received in the last period
func (tracker *Tracker) checkRate() {
	current := tracker.current()
	windowStart := current.until.Add(-rateWindow)

	tracker.received = slices.DeleteFunc(tracker.received, func(receivedAt time.Time) bool {
		return receivedAt.Before(windowStart)
	})

	if tracker.MinAverage == nil || current.since.After(windowStart) {
		// Not enough data yet
		tracker.insufficient = false
		return
	}

	average := float64(len(tracker.received)) / rateWindow.Seconds()
	tracker.insufficient = average < tracker.MinAverage(current.until.Local())

	if tracker.insufficient {
		tracker.lastInsufficient = current.until
	}
}

// Since returns the start of the uninterrupted period for which we have all messages
func (tracker *Tracker) Since() time.Time {
	since := tracker.current().since

	if tracker.lastInsufficient.After(since) {
		return tracker.lastInsufficient
	}

	return since
}

// Until returns the end of the uninterrupted period for which we have all messages.
// It is zero when nothing is known yet.
func (tracker *Tracker) Until() time.Time {
	return tracker.current().until
}

// Insufficient returns whether the upstream server is currently sending too few messages
func (tracker *Tracker) Insufficient() bool {
	return tracker.insufficient
}
