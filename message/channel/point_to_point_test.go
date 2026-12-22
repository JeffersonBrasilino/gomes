package channel_test

import (
	"context"
	"sync"
	"testing"

	"github.com/jeffersonbrasilino/gomes/message"
	"github.com/jeffersonbrasilino/gomes/message/channel"
)

func TestPointToPointReferenceName(t *testing.T) {
	t.Parallel()
	name := "test"
	reference := channel.PointToPointReferenceName(name)
	if reference != "point-to-point-channel:test" {
		t.Errorf("Expected reference name 'point-to-point-channel:test', got: %s", reference)
	}
}

func TestNewPointToPointChannel(t *testing.T) {
	t.Parallel()
	ch := channel.NewPointToPointChannel("chan1")
	if ch == nil {
		t.Error("NewPointToPointChannel should return a non-nil instance")
	}
	if ch.Name() != "chan1" {
		t.Error("Channel name should be set correctly")
	}
	t.Cleanup(func() {
		ch.Close()
		ch.Close()
	})
}

func TestPointToPoint_Send(t *testing.T) {
	t.Run("should send message successfully", func(t *testing.T) {
		t.Parallel()
		msg := &message.Message{}
		ctx := context.Background()
		ch := channel.NewPointToPointChannel("chan1")
		go ch.Send(ctx, msg)
		ch.Receive(ctx)
		t.Cleanup(func() {
			ch.Close()
		})
	})
	t.Run("should error when send message with context cancel", func(t *testing.T) {
		t.Parallel()
		ch := channel.NewPointToPointChannel("chan1")
		msg := &message.Message{}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := ch.Send(ctx, msg)
		if err.Error() != "context cancelled while sending message: context canceled" {
			t.Errorf("Send should return nil error, got: %v", err)
		}
		t.Cleanup(func() {
			ch.Close()
		})
	})

	t.Run("shoud channel has been closed", func(t *testing.T) {
		t.Parallel()
		ch := channel.NewPointToPointChannel("chan1")
		msg := &message.Message{}
		ctx := context.Background()
		ch.Close()
		err := ch.Send(ctx, msg)
		if err.Error() != "channel has not been opened" {
			t.Error("Send should return error if channel is closed")
		}
	})
}

func TestPointToPoint_Subscribe(t *testing.T) {
	t.Run("should receive message successfully", func(t *testing.T) {
		t.Parallel()
		ch := channel.NewPointToPointChannel("chan1")
		msg := &message.Message{}
		processed := make(chan bool)
		ch.Subscribe(func(m *message.Message) {
			if m == msg {
				processed <- true
			}
		})
		ch.Send(context.Background(), msg)
		<-processed
		t.Cleanup(func() {
			ch.Close()
		})
	})

	t.Run("should stop when channel is closed", func(t *testing.T) {
		t.Parallel()
		ch := channel.NewPointToPointChannel("chan1")
		msg := &message.Message{}
		processed := make(chan bool)
		ch.Subscribe(func(m *message.Message) {
			if m == msg {
				processed <- true
			}
		})
		ch.Send(context.Background(), msg)
		ch.Close()
	})
}

func TestReceive(t *testing.T) {
	t.Run("should receive message successfully", func(t *testing.T) {
		t.Parallel()
		ch := channel.NewPointToPointChannel("chan1")
		msg := &message.Message{}
		go func() {
			ch.Send(context.Background(), msg)
		}()
		receivedMsg, err := ch.Receive(context.TODO())
		if err != nil {
			t.Error("Receive should not return an error")
		}
		if receivedMsg != msg {
			t.Error("Receive should return the sent message")
		}
		t.Cleanup(func() {
			ch.Close()
		})
	})

	t.Run("should error when channel is closed", func(t *testing.T) {
		t.Parallel()
		ch := channel.NewPointToPointChannel("chan1")
		ch.Close()
		_, err := ch.Receive(context.TODO())
		if err.Error() != "channel has not been opened" {
			t.Error("Receive should return error if channel is closed")
		}
	})

	t.Run("should error when context is done", func(t *testing.T) {
		t.Parallel()
		ch := channel.NewPointToPointChannel("chan1")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := ch.Receive(ctx)
		if err.Error() != "context canceled" {
			t.Error("Receive should return error if context is cancelled")
		}
	})
}

// TestPointToPoint_ConcurrentSendDuringClose covers B-03: concurrent Send
// against Close must never panic ("send on closed channel") nor race on
// shared state. Run with -race.
func TestPointToPoint_ConcurrentSendDuringClose(t *testing.T) {
	ch := channel.NewPointToPointChannel("race")
	const senders = 50

	errs := make(chan error, senders)
	var wg sync.WaitGroup
	for i := 0; i < senders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- ch.Send(context.Background(), &message.Message{})
		}()
	}

	ch.Close()
	wg.Wait()
	close(errs)

	for err := range errs {
		if err == nil {
			t.Error("send against closed channel should fail, got nil error")
		}
	}
}

// TestPointToPoint_CloseIsIdempotent covers B-03: Close must be safe to call
// multiple times and concurrently without panicking.
func TestPointToPoint_CloseIsIdempotent(t *testing.T) {
	ch := channel.NewPointToPointChannel("idem")

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := ch.Close(); err != nil {
				t.Errorf("Close should not return error, got: %v", err)
			}
		}()
	}
	wg.Wait()

	if err := ch.Send(context.Background(), &message.Message{}); err == nil {
		t.Error("Send after close should return error")
	}
}
