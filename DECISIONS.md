# Design decisions

This document records assumptions made independently where the exercise does not prescribe exact behaviour.

## 1. Small, standard-library-only structure

Files are separated by responsibility: `request.go` parses input, `payment_processor.go` implements deterministic scheme behaviour, `connection.go` handles one socket, `server.go` coordinates connections and shutdown, and `main.go` owns process signals/configuration. This is a simulator, not a real banking/payment integration. Additional interfaces, dependency injection frameworks, persistence, and external queues would add little value.

## 2. Request framing and validation

- A request is one complete `\n`-terminated frame. A partial frame at EOF is not processed.
- The command must be exactly uppercase `PAYMENT` and there must be exactly one `|` separator.
- An amount consists only of ASCII decimal digits and must represent a positive integer (`> 0`) fitting in `uint64`.
- Leading zeroes are permitted (`PAYMENT|001` is 1); signs, whitespace, decimal points, and non-ASCII digits are not.
- A recognizable `PAYMENT|...` command with a bad value returns `Invalid amount`. A malformed command or field count returns `Invalid request`.
- The simulator accepts LF (`\n`) and CRLF (`\r\n`) input; exactly one optional `\r` immediately before LF is stripped. Outgoing responses always use LF.
- The socket reader uses a 4 KiB buffer. Frames too large for that buffer are discarded by closing the connection, an allowed behaviour for requests that cannot be safely handled.

## 3. Sequential requests, concurrent connections

Each TCP connection has one goroutine with a read-process-write loop. The server starts separate goroutines for separate connections. This allows concurrent clients without reordering responses on any single connection. A `sync.WaitGroup` tracks handler completion. Each handler sets its own socket deadlines when shutdown cancels the shared context (`context.AfterFunc`), so the server keeps no registry of live connections.

## 4. Payment delay and integer safety

Amounts up to 100 have no intentional processing delay. Amounts from 101 through 10,000 delay by their value in milliseconds. Amounts above 10,000 delay for 10 seconds. The amount is capped **before** converting to `time.Duration`, avoiding overflow for very large valid `uint64` values.

## 5. Definition of an accepted request

A request is considered accepted once the connection handler has read a complete newline-delimited frame; every accepted frame is processed. The handler checks for the shutdown deadline before reading each frame, so an incomplete frame, or a pipelined frame still buffered at the deadline, is dropped without a reply. A frame read just as the deadline passes is still processed: a payment is answered `Cancelled`, and an invalid frame gets its normal protocol rejection.

## 6. Graceful shutdown: serve until the deadline, not drain

Two interpretations of "can continue accepting requests" were considered:

- **Serve until the deadline (chosen).** Close the listener immediately, but let existing connections submit and complete further requests until the grace deadline. At the deadline, cancel unfinished requests and release idle connections.
- **Drain (rejected).** Stop reading new requests on existing connections, let only in-flight requests complete, and return as soon as they finish, as Go's `http.Server.Shutdown` does.

**Why serve until the deadline:** it matches the exercise wording most closely, and it suits a scheme simulator, which may have no other instance to take over its traffic. **Trade-off:** shutdown waits the full grace period while any client connection is open, even an idle one, and finishes early only once every connection has closed; requests sent late in the grace period may be cancelled; and pipelined frames not started before the deadline are dropped. Behind a load balancer with healthy replicas, draining would often be the better choice.

`SIGINT` and `SIGTERM` follow the same path. Shutdown closes the listener, waits for the accept loop to stop, and only then waits for connection handlers. At the deadline, a shared context cancels unfinished processing, and read deadlines release idle or partial-frame readers. Sockets are not closed until each handler has had the chance to write its final `Cancelled` response.

Further signals during shutdown are ignored, so every accepted request still gets an attempted final response. Delivery is not guaranteed: the client may disconnect, the write may fail, or the write deadline may expire. Shutdown is bounded by the grace period plus a one-second write deadline. `SIGKILL` remains available to force an immediate exit. Each server instance supports one `Serve` call and one `Shutdown` call.

## 7. Boundary races and scope limits

Cancellation is cooperative. The payment processor checks for cancellation on entry, including for undelayed amounts, and again when the delay ends, so cancellation observed before the accept decision takes priority. Cancellation that lands after that decision but before the response is written still yields `ACCEPTED`; making the decision and socket delivery atomic is not pursued because the simulator has no persistent payment side effects. Real systems would require idempotency and reconciliation safeguards.

## 8. Logging and shutdown results

`log/slog` records lifecycle events and unexpected connection I/O errors (at WARN level). Metrics such as a count of cancelled requests are left out, as the exercise excludes observability from scope. Expected cancellations are a normal shutdown outcome, not an error, so the process still exits with status 0.
