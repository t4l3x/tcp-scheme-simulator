package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"testing"
	"time"
)

// frameReadConn signals when the handler reads bytes that complete a frame, so
// a test can act once a request has reached the handler rather than merely
// been sent.
type frameReadConn struct {
	net.Conn
	frameRead chan struct{}
}

func (c *frameReadConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if bytes.IndexByte(p[:n], '\n') >= 0 {
		select {
		case c.frameRead <- struct{}{}:
		default:
		}
	}
	return n, err
}

func startPipeConnection(t *testing.T) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, reader, _ := startObservedPipeConnection(t, context.Background())
	return conn, reader
}

// startObservedPipeConnection also returns a channel that receives after the
// handler reads a complete frame.
func startObservedPipeConnection(t *testing.T, ctx context.Context) (net.Conn, *bufio.Reader, <-chan struct{}) {
	t.Helper()

	serverConn, clientConn := net.Pipe()
	observed := &frameReadConn{Conn: serverConn, frameRead: make(chan struct{}, 1)}

	if err := clientConn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		_ = serverConn.Close()
		_ = clientConn.Close()
		t.Fatalf("set client deadline: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleConnection(ctx, observed)
	}()

	t.Cleanup(func() {
		_ = clientConn.Close() // releases the handler's pending read or write
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("connection handler did not exit")
			_ = serverConn.Close()
		}
	})

	return clientConn, bufio.NewReader(clientConn), observed.frameRead
}

func TestHandleConnectionProcessesValidRequest(t *testing.T) {
	conn, reader := startPipeConnection(t)

	sendRequest(t, conn, "PAYMENT|10")
	expectResponse(t, reader, responseAccepted)
}

func TestHandleConnectionReusesConnection(t *testing.T) {
	conn, reader := startPipeConnection(t)

	tests := []struct {
		name     string
		request  string
		response string
	}{
		{"valid first request", "PAYMENT|10", responseAccepted},
		{"invalid amount", "PAYMENT|0", responseInvalidAmount},
		{"invalid command", "INVALID|10", responseInvalidRequest},
		{"valid after rejection", "PAYMENT|20", responseAccepted},
	}

	for _, tt := range tests {
		sendRequest(t, conn, tt.request)
		got, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("%s: read response: %v", tt.name, err)
		}
		if want := tt.response + "\n"; got != want {
			t.Fatalf("%s: response = %q, want %q", tt.name, got, want)
		}
	}
}

func TestHandleConnectionAcceptsCRLF(t *testing.T) {
	conn, reader := startPipeConnection(t)

	if _, err := io.WriteString(conn, "PAYMENT|10\r\n"); err != nil {
		t.Fatalf("write CRLF request: %v", err)
	}
	expectResponse(t, reader, responseAccepted)
}

// The delayed payment is answered first, so the invalid request queued behind
// it was not processed until that response was sent.
func TestHandleConnectionProcessesPipelinedRequestsInOrder(t *testing.T) {
	conn, reader := startPipeConnection(t)

	if _, err := io.WriteString(conn, "PAYMENT|200\nINVALID|10\n"); err != nil {
		t.Fatalf("write pipelined requests: %v", err)
	}

	expectResponse(t, reader, responseAccepted)
	expectResponse(t, reader, responseInvalidRequest)
}

// A frame the handler has read is admitted, so cancellation must answer it
// rather than drop it.
func TestHandleConnectionCancelsRequestReadBeforeCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, reader, frameRead := startObservedPipeConnection(t, ctx)

	sendRequest(t, conn, "PAYMENT|5000")
	select {
	case <-frameRead:
	case <-time.After(time.Second):
		t.Fatal("handler did not read the request")
	}
	cancel()

	expectResponse(t, reader, responseCancelled)
	expectEOF(t, reader)
}
