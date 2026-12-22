package endpoint_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jeffersonbrasilino/gomes/container"
	"github.com/jeffersonbrasilino/gomes/message"
	"github.com/jeffersonbrasilino/gomes/message/channel"
	"github.com/jeffersonbrasilino/gomes/message/endpoint"
)

type dummyGatewayHandler struct{}

func (d *dummyGatewayHandler) Handle(_ context.Context, msg *message.Message) (*message.Message, error) {
	if msg.GetPayload() == "payload error" {
		return nil, fmt.Errorf("payload error")
	}
	if msg.GetPayload() == "invalid payload" {
		return nil, nil
	}
	return msg, nil
}

func TestGatewayReferenceName(t *testing.T) {
	t.Parallel()
	refName := "myGateway"
	expected := "gateway:myGateway"
	result := endpoint.GatewayReferenceName(refName)
	if result != expected {
		t.Errorf("GatewayReferenceName(%s) = %s; want %s", refName, result, expected)
	}
}

func TestNewGatewayBuilder(t *testing.T) {
	t.Parallel()
	builder := endpoint.NewGatewayBuilder("ref", "channel")
	if builder == nil {
		t.Error("NewGatewayBuilder should return a non-nil instance")
	}
}

func TestMessageBuilder_WithBeforeInterceptors(t *testing.T) {
	t.Parallel()
	t.Run("should add before interceptors correctly", func(t *testing.T) {
		container := container.NewGenericContainer[any, any]()
		interceptor := &dummyGatewayHandler{}
		result, err := endpoint.NewGatewayBuilder("ref", "channel").
			WithBeforeInterceptors(interceptor).
			Build(container)
		if err != nil {
			t.Errorf("Build should return nil error, got: %v", err)
		}
		if result == nil {
			t.Error("WithBeforeInterceptors should add the interceptor")
		}
	})
}
func TestMessageBuilder_ReferenceName(t *testing.T) {
	t.Parallel()
	t.Run("should return the correct reference name", func(t *testing.T) {
		referenceName := "myGateway"
		expected := "gateway:myGateway"
		builder := endpoint.NewGatewayBuilder(referenceName, "channel")
		if expected != builder.ReferenceName() {
			t.Errorf("ReferenceName() = %s; want %s", expected, builder.ReferenceName())
		}
	})
}

func TestMessageBuilder_WithAfterInterceptors(t *testing.T) {
	t.Parallel()
	t.Run("should add after interceptors correctly", func(t *testing.T) {
		container := container.NewGenericContainer[any, any]()
		interceptor := &dummyGatewayHandler{}
		result, err := endpoint.NewGatewayBuilder("ref", "channel").
			WithAfterInterceptors(interceptor).
			Build(container)
		if err != nil {
			t.Errorf("Build should return nil error, got: %v", err)
		}
		if result == nil {
			t.Error("WithAfterInterceptors should add the interceptor")
		}
	})
}
func TestMessageBuilder_WithDeadLetterChannel(t *testing.T) {
	t.Parallel()
	t.Run("should add dead letter channel correctly", func(t *testing.T) {
		container := container.NewGenericContainer[any, any]()
		dlq := channel.NewPointToPointChannel("deadLetterChannel")
		container.Set("deadLetterChannel", dlq)
		result, err := endpoint.NewGatewayBuilder("ref", "channel").
			WithDeadLetterChannel("deadLetterChannel").
			Build(container)
		if err != nil {
			t.Errorf("Build should return nil error, got: %v", err)
		}
		if result == nil {
			t.Error("WithDeadLetterChannel should add the dead letter channel")
		}

		t.Cleanup(func() {
			dlq.Close()
		})
	})

	t.Run("should return error if dead letter channel does not exist", func(t *testing.T) {
		container := container.NewGenericContainer[any, any]()
		_, err := endpoint.NewGatewayBuilder("ref", "channel").
			WithDeadLetterChannel("nonExistentChannel").
			Build(container)
		if err == nil {
			t.Error("Build should return an error if dead letter channel does not exist")
		}
	})

	// Covers D-04: a misconfigured dead letter channel (wrong type in the
	// container) must surface as a descriptive build error, not a panic.
	t.Run("should return error if dead letter channel is not a PublisherChannel", func(t *testing.T) {
		container := container.NewGenericContainer[any, any]()
		container.Set("badDeadLetterChannel", struct{}{})

		result, err := endpoint.NewGatewayBuilder("ref", "channel").
			WithDeadLetterChannel("badDeadLetterChannel").
			Build(container)

		if err == nil {
			t.Fatal("Build should return an error when dead letter channel is not a PublisherChannel")
		}
		if !strings.Contains(err.Error(), "is not PublisherChannel") {
			t.Errorf("expected 'is not PublisherChannel' error, got: %v", err)
		}
		if result != nil {
			t.Error("Build should return nil gateway on error, got one")
		}
	})
}

// contextAwareHandler simulates a ctx-aware user handler: it releases as soon
// as the processing context is cancelled, returning its error.
type contextAwareHandler struct {
	notify chan struct{}
}

func (h *contextAwareHandler) Handle(
	ctx context.Context,
	msg *message.Message,
) (*message.Message, error) {
	<-ctx.Done()
	close(h.notify)
	return nil, ctx.Err()
}

// ignoreCtxHandler simulates a user handler that ignores cancellation: it
// finishes its work and returns a SUCCESSFUL result after Execute has already
// timed out — the exact scenario that used to leak the executeAsync goroutine
// on the success-path send (B-05).
type ignoreCtxHandler struct {
	delay  time.Duration
	notify chan struct{}
}

func (h *ignoreCtxHandler) Handle(
	ctx context.Context,
	msg *message.Message,
) (*message.Message, error) {
	time.Sleep(h.delay)
	close(h.notify)
	return msg, nil
}

// TestGateway_Execute_LateSuccessResultDoesNotLeakGoroutine covers B-05 on
// the success path: when the handler delivers its result after the caller
// already timed out, the guarded send must discard the result and let the
// goroutine exit instead of blocking forever.
func TestGateway_Execute_LateSuccessResultDoesNotLeakGoroutine(t *testing.T) {
	handler := &ignoreCtxHandler{
		delay:  100 * time.Millisecond,
		notify: make(chan struct{}),
	}
	gw := endpoint.NewGateway(handler, "ref", "channel")

	msg := message.NewMessageBuilder().
		WithChannelName("channel").
		WithMessageType(message.Command).
		WithPayload("payload").
		Build()

	before := runtime.NumGoroutine()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	res, err := gw.Execute(ctx, msg)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got: %v (result=%v)", err, res)
	}

	// The handler ignores the cancellation and finishes after the deadline.
	select {
	case <-handler.notify:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not finish")
	}

	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("goroutine leaked after timeout: before=%d after=%d", before, after)
	}
}

// TestGateway_Execute_TimeoutDoesNotLeakGoroutine covers B-05: when Execute
// returns on timeout/cancellation while the handler is still running, the
// executeAsync goroutine must terminate (guarded sends) instead of blocking
// forever on an unreceived responseChannel send.
func TestGateway_Execute_TimeoutDoesNotLeakGoroutine(t *testing.T) {
	handler := &contextAwareHandler{notify: make(chan struct{})}
	gw := endpoint.NewGateway(handler, "ref", "channel")

	msg := message.NewMessageBuilder().
		WithChannelName("channel").
		WithMessageType(message.Command).
		WithPayload("payload").
		Build()

	before := runtime.NumGoroutine()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	res, err := gw.Execute(ctx, msg)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded, got: %v (result=%v)", err, res)
	}

	// The ctx-aware handler returns as soon as the deadline fires.
	select {
	case <-handler.notify:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return after context cancellation")
	}

	// The executeAsync goroutine must exit shortly after the handler does;
	// poll instead of sleeping so the check is robust under load.
	deadline := time.Now().Add(2 * time.Second)
	for runtime.NumGoroutine() > before && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("goroutine leaked after timeout: before=%d after=%d", before, after)
	}
}
func TestMessageBuilder_WithReplyChannel(t *testing.T) {
	t.Parallel()
	t.Run("should add reply channel correctly", func(t *testing.T) {
		container := container.NewGenericContainer[any, any]()
		result, err := endpoint.NewGatewayBuilder("ref", "channel").
			WithReplyChannel("replyChannel").
			Build(container)
		if err != nil {
			t.Errorf("Build should return nil error, got: %v", err)
		}
		if result == nil {
			t.Error("WithReplyChannel should add the reply channel")
		}
	})
}
func TestNewGateway(t *testing.T) {
	t.Parallel()
	gw := endpoint.NewGateway(&dummyGatewayHandler{}, "ref", "channel")
	if gw == nil {
		t.Error("NewGateway should return a non-nil instance")
	}
}
func TestGateway_Execute(t *testing.T) {
	gw := endpoint.NewGateway(&dummyGatewayHandler{}, "ref", "channel")
	t.Run("should execute the message successfully", func(t *testing.T) {
		t.Parallel()
		msg := message.NewMessageBuilder().
			WithChannelName("channel").
			WithMessageType(message.Command).
			WithPayload("payload").
			Build()
		ctx := context.Background()
		res, err := gw.Execute(ctx, msg)
		if err != nil {
			t.Error("Execute should return a non-nil error, got:", err)
		}
		if res == nil {
			t.Error("Execute should return a non-nil result, got: nil")
		}
	})

	t.Run("should error when execute the message", func(t *testing.T) {
		t.Parallel()
		msg := message.NewMessageBuilder().
			WithChannelName("channel").
			WithMessageType(message.Command).
			WithPayload("payload error").
			Build()
		ctx := context.Background()
		res, err := gw.Execute(ctx, msg)
		if err == nil {
			t.Error("Execute should return a non-nil error, got: nil")
		}
		if res != nil {
			t.Error("Execute should return a nil result, got:", res)
		}
	})

	t.Run("should cancel the execution when context is done", func(t *testing.T) {
		t.Parallel()
		msg := message.NewMessageBuilder().
			WithChannelName("channel").
			WithMessageType(message.Command).
			WithPayload("payload").
			Build()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res, err := gw.Execute(ctx, msg)
		if err.Error() != "context canceled" {
			t.Error("Execute should return a non-nil error due to context cancellation, got: nil")
		}
		if res != nil {
			t.Error("Execute should return a nil result due to context cancellation, got:", res)
		}
	})
}
