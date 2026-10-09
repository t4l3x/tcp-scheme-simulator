package main

import (
	"context"
	"sync"
	"testing"
	"time"
)

// delayTolerance is the allowance above a required delay. The lower bound
// verifies the delay itself; the upper bound only catches gross overruns, so it
// leaves room for a busy scheduler.
const delayTolerance = 50 * time.Millisecond

// observedContext lets a test wait until processPayment has checked the
// context on entry. Cancellation after that signal exercises the in-flight
// select path instead of the already-cancelled fast path.
type observedContext struct {
	context.Context
	checked chan struct{}
	once    sync.Once
}

func (c *observedContext) Err() error {
	err := c.Context.Err()
	c.once.Do(func() { close(c.checked) })
	return err
}

func awaitPaymentResponse(t *testing.T, response <-chan string) string {
	t.Helper()

	select {
	case got := <-response:
		return got
	case <-time.After(time.Second):
		t.Fatal("payment processor did not return")
		return ""
	}
}

func TestProcessingDelay(t *testing.T) {
	tests := []struct {
		name     string
		amount   uint64
		expected time.Duration
	}{
		{
			name:     "small amount",
			amount:   1,
			expected: 0,
		},
		{
			name:     "boundary without delay",
			amount:   100,
			expected: 0,
		},
		{
			name:     "minimum delayed amount",
			amount:   101,
			expected: 101 * time.Millisecond,
		},
		{
			name:     "regular delayed amount",
			amount:   500,
			expected: 500 * time.Millisecond,
		},
		{
			name:     "maximum uncapped amount",
			amount:   10000,
			expected: 10 * time.Second,
		},
		{
			name:     "amount above maximum delay",
			amount:   10001,
			expected: 10 * time.Second,
		},
		{
			name:     "very large amount",
			amount:   1000000,
			expected: 10 * time.Second,
		},
		{
			name:     "maximum uint64 does not overflow duration",
			amount:   ^uint64(0),
			expected: 10 * time.Second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual := processingDelay(tt.amount)

			if actual != tt.expected {
				t.Fatalf(
					"processingDelay(%d) = %s, want %s",
					tt.amount,
					actual,
					tt.expected,
				)
			}
		})
	}
}

func TestProcessPaymentWithoutDelay(t *testing.T) {
	request := PaymentRequest{
		Amount: 100,
	}

	response := processPayment(context.Background(), request)

	if response != responseAccepted {
		t.Fatalf(
			"processPayment() response = %q, want %q",
			response,
			responseAccepted,
		)
	}
}

func TestProcessPaymentWithDelay(t *testing.T) {
	request := PaymentRequest{
		Amount: 101,
	}

	start := time.Now()

	response := processPayment(context.Background(), request)

	duration := time.Since(start)

	if response != responseAccepted {
		t.Fatalf(
			"processPayment() response = %q, want %q",
			response,
			responseAccepted,
		)
	}

	if want := 101 * time.Millisecond; duration < want || duration > want+delayTolerance {
		t.Fatalf(
			"processPayment() took %s, want %s to %s",
			duration,
			want,
			want+delayTolerance,
		)
	}
}

func TestProcessPaymentCancelled(t *testing.T) {
	baseCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &observedContext{
		Context: baseCtx,
		checked: make(chan struct{}),
	}

	request := PaymentRequest{
		Amount: 10000,
	}

	response := make(chan string, 1)
	go func() {
		response <- processPayment(ctx, request)
	}()

	select {
	case <-ctx.checked:
	case <-time.After(time.Second):
		t.Fatal("payment processor did not check the context")
	}

	cancel()
	got := awaitPaymentResponse(t, response)

	if got != responseCancelled {
		t.Fatalf(
			"response = %q, want %q",
			got,
			responseCancelled,
		)
	}
}

func TestProcessPaymentAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	// Covers both the undelayed and the delayed path.
	for _, amount := range []uint64{100, 10000} {
		response := make(chan string, 1)
		go func() {
			response <- processPayment(ctx, PaymentRequest{Amount: amount})
		}()

		got := awaitPaymentResponse(t, response)

		if got != responseCancelled {
			t.Fatalf(
				"processPayment(%d) response = %q, want %q",
				amount,
				got,
				responseCancelled,
			)
		}
	}
}
