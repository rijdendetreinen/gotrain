package bridge

import (
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

var start = time.Date(2027, 1, 4, 12, 0, 0, 0, time.UTC)

func at(seconds int) time.Time {
	return start.Add(time.Duration(seconds) * time.Second)
}

func expectCovered(t *testing.T, session session, now, since, until int) {
	t.Helper()

	actualSince, actualUntil, ok := session.covered(at(now))
	if !ok {
		t.Fatal("Session should cover a period")
	}
	if !actualSince.Equal(at(since)) || !actualUntil.Equal(at(until)) {
		t.Errorf("Wrong period: %v - %v", actualSince, actualUntil)
	}
}

func TestSessionCoverage(t *testing.T) {
	session := session{}

	if _, _, ok := session.covered(at(0)); ok {
		t.Error("Should not cover anything before connecting")
	}

	session.connect(at(0))
	if _, _, ok := session.covered(at(10)); ok {
		t.Error("Should not cover anything without proof that the connection works")
	}

	session.message(at(10))
	expectCovered(t, session, 12, 1, 10)

	// Quiet period: only vouch for the time in which a broken connection would have been noticed
	expectCovered(t, session, 100, 1, 70)

	session.disconnect()
	if _, _, ok := session.covered(at(101)); ok {
		t.Error("Should not cover anything when disconnected")
	}

	session.connect(at(110))
	session.message(at(115))
	expectCovered(t, session, 116, 111, 115)
}

func TestLostMessages(t *testing.T) {
	bridge := Bridge{queue: make(chan *nats.Msg, 1)}
	bridge.session.connect(at(0))

	bridge.session.message(at(5))
	bridge.enqueue(nats.NewMsg("test"), at(5))
	expectCovered(t, bridge.session, 6, 1, 5)

	// Queue is full
	bridge.session.message(at(7))
	bridge.enqueue(nats.NewMsg("test"), at(7))
	if _, _, ok := bridge.session.covered(at(8)); ok {
		t.Error("Should not cover the time of a lost message")
	}

	<-bridge.queue
	bridge.session.message(at(9))
	bridge.enqueue(nats.NewMsg("test"), at(9))
	expectCovered(t, bridge.session, 10, 7, 9)
}
