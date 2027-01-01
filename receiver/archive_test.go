package receiver

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"testing"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/rijdendetreinen/gotrain/models"
)

// fakeMessage records how a message was acknowledged
type fakeMessage struct {
	jetstream.Msg
	data     []byte
	result   string
	extended int
}

func (msg *fakeMessage) Data() []byte      { return msg.data }
func (msg *fakeMessage) Ack() error        { msg.result = "ack"; return nil }
func (msg *fakeMessage) Nak() error        { msg.result = "nak"; return nil }
func (msg *fakeMessage) Term() error       { msg.result = "term"; return nil }
func (msg *fakeMessage) InProgress() error { msg.extended++; return nil }

func serviceMessage(t *testing.T) *fakeMessage {
	t.Helper()

	xml, err := os.ReadFile("../parsers/testdata/service.xml")
	if err != nil {
		t.Fatal(err)
	}

	var buffer bytes.Buffer
	writer := gzip.NewWriter(&buffer)
	writer.Write(xml)
	writer.Close()

	return &fakeMessage{data: buffer.Bytes()}
}

func TestArchiveMessageRetriesUntilQueued(t *testing.T) {
	msg := serviceMessage(t)
	attempts := 0

	err := archiveMessage(context.Background(), msg, func(service models.Service) error {
		if service.ID == "" {
			t.Error("Service was not parsed")
		}
		if msg.result != "" {
			t.Error("Message was acknowledged before it was queued")
		}
		attempts++
		if attempts < 3 {
			return errors.New("queue unavailable")
		}
		return nil
	})

	if err != nil || attempts != 3 || msg.result != "ack" || msg.extended != 2 {
		t.Errorf("Unexpected result: err=%v attempts=%d result=%s extended=%d", err, attempts, msg.result, msg.extended)
	}
}

func TestArchiveMessageIsReturnedOnShutdown(t *testing.T) {
	msg := serviceMessage(t)
	ctx, cancel := context.WithCancel(context.Background())

	err := archiveMessage(ctx, msg, func(models.Service) error {
		cancel()
		return errors.New("queue unavailable")
	})

	if !errors.Is(err, context.Canceled) || msg.result != "nak" {
		t.Errorf("Unexpected result: err=%v result=%s", err, msg.result)
	}
}

func TestArchiveMessageSkipsInvalidMessages(t *testing.T) {
	msg := &fakeMessage{data: []byte("not a gzipped message")}

	err := archiveMessage(context.Background(), msg, func(models.Service) error {
		t.Error("Invalid message should not be queued")
		return nil
	})

	if err != nil || msg.result != "term" {
		t.Errorf("Unexpected result: err=%v result=%s", err, msg.result)
	}
}
