package main

import (
	"errors"
	"testing"
)

func TestParseRequestValid(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		amount uint64
	}{
		{
			name:   "minimum positive amount",
			input:  "PAYMENT|1",
			amount: 1,
		},
		{
			name:   "amount without delay",
			input:  "PAYMENT|100",
			amount: 100,
		},
		{
			name:   "amount requiring delay",
			input:  "PAYMENT|101",
			amount: 101,
		},
		{
			name:   "maximum uncapped delay amount",
			input:  "PAYMENT|10000",
			amount: 10000,
		},
		{
			name:   "amount above delay cap",
			input:  "PAYMENT|10001",
			amount: 10001,
		},
		{
			name:   "leading zeroes",
			input:  "PAYMENT|001",
			amount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request, err := parseRequest(tt.input)
			if err != nil {
				t.Fatalf("parseRequest() unexpected error: %v", err)
			}

			if request.Amount != tt.amount {
				t.Fatalf(
					"parseRequest() amount = %d, want %d",
					request.Amount,
					tt.amount,
				)
			}
		})
	}
}

func TestParseRequestInvalidRequest(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{
			name:  "missing separator",
			input: "PAYMENT",
		},
		{
			name:  "wrong command",
			input: "HELLO|100",
		},
		{
			name:  "missing command",
			input: "|100",
		},
		{
			name:  "too many fields",
			input: "PAYMENT|100|extra",
		},
		{
			name:  "lowercase command",
			input: "payment|100",
		},
		{
			name:  "empty request",
			input: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseRequest(tt.input)

			if !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf(
					"parseRequest() error = %v, want %v",
					err,
					ErrInvalidRequest,
				)
			}
		})
	}
}

func TestParseRequestInvalidAmount(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{
			name:  "missing amount",
			input: "PAYMENT|",
		},
		{
			name:  "zero",
			input: "PAYMENT|0",
		},
		{
			name:  "negative amount",
			input: "PAYMENT|-1",
		},
		{
			name:  "positive sign",
			input: "PAYMENT|+1",
		},
		{
			name:  "decimal amount",
			input: "PAYMENT|10.5",
		},
		{
			name:  "text amount",
			input: "PAYMENT|hello",
		},
		{
			name:  "leading whitespace",
			input: "PAYMENT| 10",
		},
		{
			name:  "trailing whitespace",
			input: "PAYMENT|10 ",
		},
		{
			name:  "amount overflow",
			input: "PAYMENT|999999999999999999999999999999999999999999",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := parseRequest(tt.input)

			if !errors.Is(err, ErrInvalidAmount) {
				t.Fatalf(
					"parseRequest() error = %v, want %v",
					err,
					ErrInvalidAmount,
				)
			}
		})
	}
}
