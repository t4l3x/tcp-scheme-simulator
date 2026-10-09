package main

import (
	"errors"
	"strconv"
	"strings"
)

var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidAmount  = errors.New("invalid amount")
)

type PaymentRequest struct {
	Amount uint64
}

func parseRequest(request string) (PaymentRequest, error) {
	parts := strings.Split(request, "|")
	if len(parts) != 2 || parts[0] != "PAYMENT" {
		return PaymentRequest{}, ErrInvalidRequest
	}

	amount, err := strconv.ParseUint(parts[1], 10, 64)
	if err != nil {
		return PaymentRequest{}, ErrInvalidAmount
	}
	if amount == 0 {
		return PaymentRequest{}, ErrInvalidAmount
	}

	return PaymentRequest{
		Amount: amount,
	}, nil
}
