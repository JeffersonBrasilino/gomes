// Package channel provides publish-subscribe messaging channels for the message system.
//
// This package implements the Publish-Subscribe Channel pattern from Enterprise
// Integration Patterns, enabling one-to-many message distribution where a single
// publisher can send messages to multiple subscribers. It provides asynchronous
// message broadcasting with support for multiple concurrent subscribers.
//
// The PubSubChannel implementation supports:
// - One-to-many message broadcasting
// - Multiple concurrent subscribers
// - Asynchronous message processing
// - Graceful channel closure and resource cleanup
// - Thread-safe operations with proper state management
package channel

import (
	"context"
	"fmt"
	"sync"

	"github.com/jeffersonbrasilino/gomes/message"
)

// PubSubChannel implements a publish-subscribe messaging channel where messages
// are broadcast to all registered subscribers.
type PubSubChannel struct {
	channel   chan *message.Message
	name      string
	done      chan struct{}
	closeOnce sync.Once
}

// NewPubSubChannel creates a new publish-subscribe channel instance.
//
// Parameters:
//   - name: the name identifier for the channel
//
// Returns:
//   - *PubSubChannel: a new configured publish-subscribe channel
func NewPubSubChannel(name string) *PubSubChannel {
	return &PubSubChannel{
		name:    name,
		channel: make(chan *message.Message),
		done:    make(chan struct{}),
	}
}

// Send publishes a message to all registered subscribers.
//
// Parameters:
//   - ctx: context for cancellation control
//   - msg: the message to be published
//
// Returns:
//   - error: error if the channel is closed or the context is cancelled
func (p *PubSubChannel) Send(ctx context.Context, msg *message.Message) error {
	select {
	case p.channel <- msg:
		return nil
	case <-p.done:
		return fmt.Errorf("channel has not been opened")
	case <-ctx.Done():
		return fmt.Errorf("context cancelled while sending message: %v", ctx.Err())
	}
}

// Subscribe registers one or more callback functions to receive published messages.
// Each callback is executed in a separate goroutine for each received message.
// The subscriber goroutine exits when the channel is closed.
//
// Parameters:
//   - callable: variable number of functions to be called for each received message
func (p *PubSubChannel) Subscribe(callable ...func(m *message.Message)) {
	go func() {
		for {
			select {
			case <-p.done:
				return
			case m, ok := <-p.channel:
				if !ok {
					return
				}
				for _, call := range callable {
					go call(m)
				}
			}
		}
	}()
}

// Unsubscribe closes the publish-subscribe channel and stops accepting new
// messages. It is idempotent and safe to call concurrently with Send: blocked
// sends unblock with an error instead of panicking.
//
// Returns:
//   - error: error if closing the channel fails (typically nil)
func (p *PubSubChannel) Unsubscribe() error {
	p.closeOnce.Do(func() {
		close(p.done)
	})
	return nil
}

// Name returns the name identifier of the publish-subscribe channel.
//
// Returns:
//   - string: the channel name
func (p *PubSubChannel) Name() string {
	return p.name
}
