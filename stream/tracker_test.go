package stream

import (
	"testing"
	"time"
)

var start = time.Date(2027, 1, 4, 12, 0, 0, 0, time.Local)

func at(seconds int) time.Time {
	return start.Add(time.Duration(seconds) * time.Second)
}

// feed simulates a stream, in which every item gets the next sequence number
type feed struct {
	tracker  Tracker
	sequence uint64
}

func (feed *feed) heartbeat(stored, since, until int) {
	feed.sequence++
	feed.tracker.Next(feed.sequence, at(stored))
	feed.tracker.Heartbeat(Heartbeat{Since: at(since), Until: at(until)})
}

func (feed *feed) message(stored int) {
	feed.sequence++
	feed.tracker.Next(feed.sequence, at(stored))
	feed.tracker.Message(at(stored))
}

func (feed *feed) expect(t *testing.T, since, until int) {
	t.Helper()

	if !feed.tracker.Since().Equal(at(since)) || !feed.tracker.Until().Equal(at(until)) {
		t.Errorf("Wrong period: expected %d - %d, but got %v - %v", since, until,
			feed.tracker.Since().Sub(start).Seconds(), feed.tracker.Until().Sub(start).Seconds())
	}
}

func TestTrackerStartsAtFirstMessage(t *testing.T) {
	feed := feed{}

	if !feed.tracker.Until().IsZero() {
		t.Error("New tracker should not cover anything")
	}

	// The bridge has been running for much longer, but we start reading at 0
	feed.message(0)
	feed.heartbeat(5, -5000, 5)
	feed.expect(t, 0, 5)
	feed.heartbeat(10, -5000, 10)
	feed.expect(t, 0, 10)
}

func TestTrackerGap(t *testing.T) {
	feed := feed{}

	feed.heartbeat(0, -100, -1)
	feed.heartbeat(5, -100, 5)
	feed.expect(t, 0, 5)

	// Bridge has been reconnected:
	feed.heartbeat(20, 15, 20)
	feed.expect(t, 0, 5) // Could still be filled by another bridge
	feed.heartbeat(55, 15, 55)
	feed.expect(t, 15, 55)
}

func TestTrackerMultipleBridges(t *testing.T) {
	feed := feed{}

	// Bridge A
	feed.heartbeat(0, -100, -1)
	feed.heartbeat(5, -100, 5)
	// Bridge B is started, and A stops
	feed.heartbeat(10, -100, 10)
	feed.heartbeat(11, 8, 11)
	feed.heartbeat(30, 8, 30)
	// Bridge A returns while B is still running
	feed.heartbeat(35, 32, 35)
	feed.expect(t, 0, 30)
	feed.heartbeat(36, 8, 36)
	feed.expect(t, 0, 36)

	// Both are disconnected
	feed.heartbeat(100, 45, 100)
	feed.expect(t, 45, 100)
}

func TestTrackerDelayedBridgeFillsGap(t *testing.T) {
	feed := feed{}

	feed.heartbeat(0, -100, -1)
	feed.heartbeat(5, -100, 5)
	feed.heartbeat(80, 45, 80)
	feed.expect(t, 45, 80)

	// Another bridge was connected all the time, but could not reach NATS until now
	feed.heartbeat(81, -100, 48)
	feed.expect(t, 0, 80)
}

func TestTrackerExpiredMessages(t *testing.T) {
	feed := feed{}

	feed.heartbeat(0, -100, -1)
	feed.heartbeat(5, -100, 5)

	// We were disconnected for too long, and messages have been removed from the stream
	feed.sequence += 1000
	feed.heartbeat(5000, -100, 5000)
	feed.heartbeat(5005, -100, 5005)
	feed.expect(t, 5000, 5005)
}

func TestTrackerInsufficientMessages(t *testing.T) {
	feed := feed{}
	feed.tracker.MinAverage = func(time.Time) float64 { return float64(1) / 60 }

	receive := func(from, to, interval int) {
		for second := from; second < to; second += 5 {
			if interval > 0 && second%interval == 0 {
				feed.message(second)
			}
			feed.heartbeat(second, -100, second)
		}
	}

	receive(0, 3600, 5)
	feed.expect(t, 0, 3595)

	// The bridge is connected, but the upstream server doesn't send any messages
	receive(3600, 5400, 0)
	if !feed.tracker.Insufficient() {
		t.Error("Should detect that upstream server is down")
	}

	// Messages are sent again. The period starts when enough messages are received.
	receive(5400, 9000, 5)
	if feed.tracker.Insufficient() {
		t.Error("Should detect that upstream server is up")
	}
	if feed.tracker.Since().Before(at(5400)) || feed.tracker.Since().After(at(5500)) {
		t.Errorf("Wrong start of period after upstream downtime: %v", feed.tracker.Since())
	}
}

func TestNames(t *testing.T) {
	if Name("departures") != "INFOPLUS_DEPARTURES" {
		t.Error("Wrong stream name")
	}
	if DataSubject("departures") != "infoplus.departures.data" {
		t.Error("Wrong data subject")
	}
	if HeartbeatSubject("departures") != "infoplus.departures.heartbeat" {
		t.Error("Wrong heartbeat subject")
	}
}
