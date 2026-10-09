package main

import (
	"context"
	"time"
)

const (
	maxUndelayedAmount = 100
	maxDelay           = 10 * time.Second
	maxDelayedAmount   = uint64(maxDelay / time.Millisecond)
)

func processingDelay(amount uint64) time.Duration {
	if amount <= maxUndelayedAmount {
		return 0
	}

	// Cap before converting, so large uint64 values cannot overflow time.Duration.
	if amount > maxDelayedAmount {
		return maxDelay
	}

	return time.Duration(amount) * time.Millisecond
}

func processPayment(ctx context.Context, request PaymentRequest) string {
	// Cancellation can land after the connection handler admitted the frame.
	if ctx.Err() != nil {
		return responseCancelled
	}

	delay := processingDelay(request.Amount)

	if delay == 0 {
		return responseAccepted
	}

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return responseCancelled

	case <-timer.C:
		// select picks randomly when both are ready; cancellation takes priority.
		if ctx.Err() != nil {
			return responseCancelled
		}
		return responseAccepted
	}
}
