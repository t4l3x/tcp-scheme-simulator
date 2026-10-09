package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"
)

const (
	responseAccepted       = "RESPONSE|ACCEPTED|Transaction processed"
	responseCancelled      = "RESPONSE|REJECTED|Cancelled"
	responseInvalidRequest = "RESPONSE|REJECTED|Invalid request"
	responseInvalidAmount  = "RESPONSE|REJECTED|Invalid amount"
)

const (
	maxFrameSize         = 4096
	shutdownWriteTimeout = time.Second
)

func handleConnection(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	// At the grace deadline, release a blocked read and give the handler a
	// bounded opportunity to write its final response before the socket closes.
	stop := context.AfterFunc(ctx, func() {
		now := time.Now()
		_ = conn.SetReadDeadline(now)
		_ = conn.SetWriteDeadline(now.Add(shutdownWriteTimeout))
	})
	defer stop()

	reader := bufio.NewReaderSize(conn, maxFrameSize)
	for {
		// Stop admitting frames at the grace deadline, including pipelined frames
		// already buffered. Once read, a frame is processed and answered.
		if ctx.Err() != nil {
			return
		}

		line, err := reader.ReadSlice('\n')
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrDeadlineExceeded) {
				slog.Warn("TCP read failed", "remote", conn.RemoteAddr().String(), "error", err)
			}
			return
		}

		raw := strings.TrimSuffix(string(line[:len(line)-1]), "\r")
		response := handleRequest(ctx, raw)

		if _, err := io.WriteString(conn, response+"\n"); err != nil {
			slog.Warn("TCP write failed", "remote", conn.RemoteAddr().String(), "error", err)
			return
		}
	}
}

func handleRequest(ctx context.Context, raw string) string {
	request, err := parseRequest(raw)
	if err != nil {
		if errors.Is(err, ErrInvalidAmount) {
			return responseInvalidAmount
		}
		return responseInvalidRequest
	}
	return processPayment(ctx, request)
}
