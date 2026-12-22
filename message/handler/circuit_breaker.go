package handler

// NOTE: circuitBreaker is NOT wired into the gateway pipeline yet — it is
// deferred future work. When re-enabling, give it per-instance state (one
// circuit per gateway, not package-level globals), a sentinel error
// preserving the original cause, and dedicated tests (with -race).

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffersonbrasilino/gomes/message"
)

const (
	defaultMaxFailures  = 3
	defaultHalfOpenTime = 10 * time.Second
)

var (
	maxFailures  = defaultMaxFailures
	halfOpenTime = defaultHalfOpenTime
)

// init carrega a configuração do circuit breaker das variáveis de ambiente,
// mantendo os valores padrão quando não definidas ou inválidas.
func init() {
	if v := os.Getenv("GOMES_CIRCUIT_BREAKER_MAX_FAILURES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			maxFailures = n
		}
	}

	if v := os.Getenv("GOMES_CIRCUIT_BREAKER_HALF_OPEN_TIME"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			halfOpenTime = d
		}
	}
}

// Shared circuit state across all goroutines and circuitBreaker instances:
// a failure observed by any processor opens the circuit for every one of them.
// All reads and writes happen under mu.
var (
	isCircuitOpen   bool
	halfOpenProbe   bool
	circuitOpenTime time.Time
	countFailure    int
	mu              sync.Mutex
)

// stateDirty flags that the shared state needs maintenance. It allows the
// common all-success path to skip locking and redundant resets entirely:
// failures set it (under mu), a successful request clears it (under mu).
var stateDirty atomic.Bool

type circuitBreaker struct {
	handler message.MessageHandler
}

func NewCircuitBreaker(h message.MessageHandler) *circuitBreaker {
	return &circuitBreaker{handler: h}
}

func (c *circuitBreaker) Handle(
	ctx context.Context,
	msg *message.Message,
) (*message.Message, error) {

	if !c.canPass() {
		return nil, errors.New("circuit breaker is open")
	}

	resultMessage, err := c.handler.Handle(ctx, msg)
	if err != nil {
		if c.registerFailure() {
			return nil, errors.New("circuit breaker is open")
		}
		return resultMessage, err
	}

	if stateDirty.Load() {
		c.registerSuccess()
	}
	return resultMessage, nil
}

// canPass reports whether a request may proceed and performs the
// open -> half-open transition once halfOpenTime has elapsed.
// In half-open, a single probe request is allowed through.
func (c *circuitBreaker) canPass() bool {
	mu.Lock()
	defer mu.Unlock()

	if !isCircuitOpen {
		return true
	}

	if time.Since(circuitOpenTime) > halfOpenTime && !halfOpenProbe {
		halfOpenProbe = true
		return true
	}
	return false
}

// registerFailure records a failure and opens (or reopens) the circuit when
// the failure threshold is reached. It re-arms the half-open timer so the
// next probe only happens after halfOpenTime. Returns true when the circuit
// is open after this failure.
func (c *circuitBreaker) registerFailure() bool {
	mu.Lock()
	defer mu.Unlock()

	countFailure++
	if isCircuitOpen || countFailure >= maxFailures {
		isCircuitOpen = true
		halfOpenProbe = false
		circuitOpenTime = time.Now()
		stateDirty.Store(true)
		return true
	}
	stateDirty.Store(true)
	return false
}

// registerSuccess resets the failure counter after a successful request.
// When the request was a half-open probe, it closes the circuit.
func (c *circuitBreaker) registerSuccess() {
	mu.Lock()
	defer mu.Unlock()

	countFailure = 0
	isCircuitOpen = false
	halfOpenProbe = false
	stateDirty.Store(false)
}
