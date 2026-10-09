package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

type runningServer struct {
	server       *Server
	address      string
	serveErr     chan error
	shutdownDone chan struct{}
}

func startTestServer(t *testing.T) *runningServer {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	rs := &runningServer{
		server:   NewServer(listener),
		address:  listener.Addr().String(),
		serveErr: make(chan error, 1),
	}

	go func() {
		rs.serveErr <- rs.server.Serve()
	}()

	t.Cleanup(func() {
		if rs.shutdownDone == nil {
			rs.beginShutdown(t, 0)
		}
		rs.awaitShutdown(t)
	})

	return rs
}

// beginShutdown returns once Serve has returned.
// Therefore, new connections are refused but existing ones may still be used.
func (rs *runningServer) beginShutdown(t *testing.T, grace time.Duration) {
	t.Helper()
	done := make(chan struct{})
	rs.shutdownDone = done
	go func() {
		rs.server.Shutdown(grace)
		close(done)
	}()

	select {
	case err := <-rs.serveErr:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after shutdown began")
	}
}

func (rs *runningServer) awaitShutdown(t *testing.T) {
	t.Helper()
	rs.awaitShutdownWithin(t, 3*time.Second)
}

func (rs *runningServer) awaitShutdownWithin(t *testing.T, timeout time.Duration) {
	t.Helper()
	select {
	case <-rs.shutdownDone:
	case <-time.After(timeout):
		t.Fatalf("Shutdown did not return within %s", timeout)
	}
}

func (rs *runningServer) expectShutdownRunning(t *testing.T, duration time.Duration) {
	t.Helper()
	select {
	case <-rs.shutdownDone:
		t.Fatal("Shutdown returned while an accepted connection was still open")
	case <-time.After(duration):
	}
}

func dialTestServer(t *testing.T, address string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", address, time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatalf("set client deadline: %v", err)
	}
	return conn, bufio.NewReader(conn)
}

// dialAccepted completes one round trip, proving the server has accepted the
// connection before the test starts a shutdown.
func dialAccepted(t *testing.T, address string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, reader := dialTestServer(t, address)
	sendRequest(t, conn, "PAYMENT|1")
	expectResponse(t, reader, responseAccepted)
	return conn, reader
}

func sendRequest(t *testing.T, conn net.Conn, request string) {
	t.Helper()
	if _, err := fmt.Fprintf(conn, "%s\n", request); err != nil {
		t.Fatalf("write %q: %v", request, err)
	}
}

func expectResponse(t *testing.T, reader *bufio.Reader, want string) {
	t.Helper()
	got, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	if got != want+"\n" {
		t.Fatalf("response = %q; want %q", got, want+"\n")
	}
}

func expectEOF(t *testing.T, reader *bufio.Reader) {
	t.Helper()
	got, err := reader.ReadString('\n')
	if !errors.Is(err, io.EOF) {
		t.Fatalf("read = (%q, %v); want EOF", got, err)
	}
	if got != "" {
		t.Fatalf("unexpected bytes before EOF: %q", got)
	}
}

func TestPaymentDelayOverTCP(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialAccepted(t, rs.address)

	started := time.Now()
	sendRequest(t, conn, "PAYMENT|200")
	expectResponse(t, reader, responseAccepted)
	elapsed := time.Since(started)

	if want := 200 * time.Millisecond; elapsed < want || elapsed > want+delayTolerance {
		t.Fatalf("PAYMENT|200 took %s, want %s to %s", elapsed, want, want+delayTolerance)
	}
}

func TestShutdownRefusesNewConnectionsDuringGrace(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialAccepted(t, rs.address)

	// The open connection holds shutdown in grace; closing it ends grace early.
	rs.beginShutdown(t, 5*time.Second)

	if newConn, err := net.DialTimeout("tcp", rs.address, time.Second); err == nil {
		_ = newConn.Close()
		t.Fatal("new TCP connection succeeded during shutdown grace period")
	}

	// Still served, so the refusal above happened during grace.
	sendRequest(t, conn, "PAYMENT|10")
	expectResponse(t, reader, responseAccepted)

	_ = conn.Close()
	rs.awaitShutdown(t)
}

func TestExistingConnectionAcceptsRequestDuringGrace(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialAccepted(t, rs.address)

	rs.beginShutdown(t, 400*time.Millisecond)

	sendRequest(t, conn, "PAYMENT|20")
	expectResponse(t, reader, responseAccepted)
	rs.awaitShutdown(t)
}

// Over TCP, the handler may read these requests only after shutdown begins;
// both cases are served the same way. TestHandleConnectionCancelsRequestReadBeforeCancellation
// pins down a request read before cancellation.
func TestDelayedRequestFinishesWithinGrace(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialAccepted(t, rs.address)

	sendRequest(t, conn, "PAYMENT|200")
	rs.beginShutdown(t, 400*time.Millisecond)
	expectResponse(t, reader, responseAccepted)
	rs.awaitShutdown(t)
}

func TestDelayedRequestIsCancelledAtGraceDeadline(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialAccepted(t, rs.address)

	sendRequest(t, conn, "PAYMENT|5000")

	grace := 250 * time.Millisecond
	started := time.Now()
	rs.beginShutdown(t, grace)
	expectResponse(t, reader, responseCancelled)
	elapsed := time.Since(started)

	if elapsed < grace-40*time.Millisecond {
		t.Fatalf("cancelled too early: elapsed=%s grace=%s", elapsed, grace)
	}
	if elapsed > grace+350*time.Millisecond {
		t.Fatalf("cancelled too late: elapsed=%s grace=%s", elapsed, grace)
	}

	rs.awaitShutdown(t)
}

func TestRequestArrivingMidGraceIsCancelled(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialAccepted(t, rs.address)

	grace := 250 * time.Millisecond
	started := time.Now()
	rs.beginShutdown(t, grace)

	// beginShutdown has returned, so this request arrives during grace.
	sendRequest(t, conn, "PAYMENT|5000")
	expectResponse(t, reader, responseCancelled)

	elapsed := time.Since(started)
	if elapsed < grace-40*time.Millisecond {
		t.Fatalf("cancelled before grace expired: elapsed=%s grace=%s", elapsed, grace)
	}
	if elapsed > grace+350*time.Millisecond {
		t.Fatalf("cancelled too late: elapsed=%s grace=%s", elapsed, grace)
	}
	rs.awaitShutdown(t)
}

func TestPipelinedSecondFrameIsDroppedAfterGrace(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialAccepted(t, rs.address)

	if _, err := io.WriteString(conn, "PAYMENT|5000\nPAYMENT|10\n"); err != nil {
		t.Fatalf("write pipelined requests: %v", err)
	}

	rs.beginShutdown(t, 300*time.Millisecond)
	expectResponse(t, reader, responseCancelled)
	expectEOF(t, reader)
	rs.awaitShutdown(t)
}

func TestShutdownCancelsRequestsOnEveryConnection(t *testing.T) {
	rs := startTestServer(t)
	first, firstReader := dialAccepted(t, rs.address)
	second, secondReader := dialAccepted(t, rs.address)

	sendRequest(t, first, "PAYMENT|5000")
	sendRequest(t, second, "PAYMENT|6000")

	rs.beginShutdown(t, 250*time.Millisecond)
	expectResponse(t, firstReader, responseCancelled)
	expectResponse(t, secondReader, responseCancelled)
	rs.awaitShutdown(t)
}

func TestIdleConnectionClosesAfterGrace(t *testing.T) {
	rs := startTestServer(t)
	_, reader := dialAccepted(t, rs.address)

	rs.beginShutdown(t, 120*time.Millisecond)
	expectEOF(t, reader)
	rs.awaitShutdown(t)
}

func TestPartialRequestDiscardedAfterGrace(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialAccepted(t, rs.address)

	if _, err := io.WriteString(conn, "PAYM"); err != nil {
		t.Fatalf("write partial request: %v", err)
	}

	rs.beginShutdown(t, 120*time.Millisecond)
	expectEOF(t, reader)
	rs.awaitShutdown(t)
}

func TestShutdownWaitsForGraceWithOpenConnection(t *testing.T) {
	rs := startTestServer(t)
	dialAccepted(t, rs.address)

	grace := 120 * time.Millisecond

	started := time.Now()
	rs.beginShutdown(t, grace)
	rs.awaitShutdown(t)
	elapsed := time.Since(started)

	if elapsed < grace-20*time.Millisecond {
		t.Fatalf("Shutdown took %s, expected to wait for full grace %s", elapsed, grace)
	}
	if elapsed > grace+350*time.Millisecond {
		t.Fatalf("Shutdown took %s, expected at most %s", elapsed, grace+350*time.Millisecond)
	}
}

func TestShutdownReturnsEarlyWithoutConnections(t *testing.T) {
	rs := startTestServer(t)

	// A long grace period makes waiting for the deadline distinguishable from
	// returning because there are no handlers, without slowing the success path.
	rs.beginShutdown(t, 5*time.Second)
	rs.awaitShutdownWithin(t, time.Second)
}

func TestShutdownReturnsEarlyWhenLastConnectionCloses(t *testing.T) {
	rs := startTestServer(t)
	conn, _ := dialAccepted(t, rs.address)

	rs.beginShutdown(t, 5*time.Second)
	rs.expectShutdownRunning(t, 50*time.Millisecond)

	if err := conn.Close(); err != nil {
		t.Fatalf("close connection: %v", err)
	}
	rs.awaitShutdownWithin(t, time.Second)
}

func TestLargestFrameIsAccepted(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialTestServer(t, rs.address)

	// With its LF, the frame exactly fills the read buffer.
	amount := strings.Repeat("0", maxFrameSize-len("PAYMENT|")-2) + "1"
	sendRequest(t, conn, "PAYMENT|"+amount)
	expectResponse(t, reader, responseAccepted)
}

func TestOversizedFrameClosesConnection(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialTestServer(t, rs.address)

	// Fills the read buffer with no LF, so ReadSlice fails with bufio.ErrBufferFull.
	frame := "PAYMENT|" + strings.Repeat("9", maxFrameSize-len("PAYMENT|"))
	if _, err := io.WriteString(conn, frame); err != nil {
		t.Fatalf("write oversized frame: %v", err)
	}

	expectEOF(t, reader)
}

// A TCP half-close signals EOF while keeping the client's read side open.
// It must not turn an incomplete request into a valid protocol message.
func TestPartialFrameAtWriteEOFHasNoResponse(t *testing.T) {
	rs := startTestServer(t)
	conn, reader := dialTestServer(t, rs.address)

	tcpConn, ok := conn.(*net.TCPConn)
	if !ok {
		t.Fatalf("connection type = %T, want *net.TCPConn", conn)
	}
	if _, err := io.WriteString(tcpConn, "PAYM"); err != nil {
		t.Fatalf("write partial frame: %v", err)
	}
	if err := tcpConn.CloseWrite(); err != nil {
		t.Fatalf("half-close write side: %v", err)
	}

	expectEOF(t, reader)
}

func TestServerHandlesConnectionsConcurrently(t *testing.T) {
	rs := startTestServer(t)
	slowConn, slowReader := dialTestServer(t, rs.address)
	fastConn, fastReader := dialTestServer(t, rs.address)

	sendRequest(t, slowConn, "PAYMENT|1000")
	sendRequest(t, fastConn, "PAYMENT|10")

	type result struct {
		connection string
		response   string
		err        error
	}
	responses := make(chan result, 2)

	readResponse := func(connection string, reader *bufio.Reader) {
		response, err := reader.ReadString('\n')
		responses <- result{connection: connection, response: response, err: err}
	}

	go readResponse("slow", slowReader)
	go readResponse("fast", fastReader)

	first := <-responses
	if first.err != nil {
		t.Fatalf("read %s response: %v", first.connection, first.err)
	}
	if first.connection != "fast" {
		t.Fatal("slow connection responded before fast connection; connections may be processed serially")
	}
	if first.response != responseAccepted+"\n" {
		t.Fatalf("fast response = %q; want %q", first.response, responseAccepted+"\n")
	}

	second := <-responses
	if second.err != nil {
		t.Fatalf("read %s response: %v", second.connection, second.err)
	}
	if second.connection != "slow" {
		t.Fatalf("second response came from %s connection; want slow", second.connection)
	}
	if second.response != responseAccepted+"\n" {
		t.Fatalf("slow response = %q; want %q", second.response, responseAccepted+"\n")
	}
}
