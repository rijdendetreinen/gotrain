package bridge

import "time"

// detectionTime is the time within which a broken upstream connection is detected (see the TCP keepalive settings).
// During a quiet period we can't be sure about anything more recent than this.
const detectionTime = 30 * time.Second

// subscribeTime is the time it may take before the upstream server has processed our subscriptions
const subscribeTime = time.Second

// session tracks the period in which we were connected to the upstream server
type session struct {
	connected   bool
	since       time.Time
	lastMessage time.Time
}

func (session *session) connect(now time.Time) {
	session.connected = true
	session.since = now.Add(subscribeTime)
}

func (session *session) disconnect() {
	session.connected = false
}

func (session *session) message(now time.Time) {
	session.lastMessage = now
}

// lost must be called when a message could not be forwarded
func (session *session) lost(now time.Time) {
	if now.After(session.since) {
		session.since = now
	}
}

// covered returns the period for which we can guarantee that we have received everything
func (session *session) covered(now time.Time) (since, until time.Time, ok bool) {
	if !session.connected {
		return
	}

	// A message proves that the connection was still working. Without messages, a broken connection would
	// have been detected after a while.
	until = now.Add(-detectionTime)
	if session.lastMessage.After(until) {
		until = session.lastMessage
	}

	return session.since, until, until.After(session.since)
}
