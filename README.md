# Form3 Scheme Simulator

A small TCP payment-scheme simulator written in Go. It implements the newline-delimited protocol and graceful-shutdown behaviour described in the Form3 take-home exercise.

## Requirements

- Go 1.23 or newer (the implementation uses only the standard library).
- An available TCP port `8080`.

## Build and run

```bash
go build -o simulator .
./simulator
```

For development, `go run .` also works.

The server listens on `:8080` (all interfaces). Configuration is kept in `main.go`:

```go
const (
	listenAddress = ":8080"
	shutdownGrace = 3 * time.Second
)
```

## Protocol

One TCP connection can carry multiple requests. Each request and response ends with a line-feed (`\n`). Requests on the same connection are processed sequentially; separate connections are handled concurrently.

| Request | Response | Processing delay |
|---|---|---|
| `PAYMENT\|10` | `RESPONSE\|ACCEPTED\|Transaction processed` | None |
| `PAYMENT\|200` | `RESPONSE\|ACCEPTED\|Transaction processed` | At least 200 ms |
| `PAYMENT\|20000` | `RESPONSE\|ACCEPTED\|Transaction processed` | At least 10 seconds |
| `PAYMENT\|0` | `RESPONSE\|REJECTED\|Invalid amount` | None |
| `PAYMENT\|abc` | `RESPONSE\|REJECTED\|Invalid amount` | None |
| `INVALID\|10` | `RESPONSE\|REJECTED\|Invalid request` | None |

To try it manually, connect with a TCP client such as `nc 127.0.0.1 8080` and enter lines such as `PAYMENT|10` and `PAYMENT|200`. Keep the connection open to send multiple lines.

## Graceful shutdown

Send `SIGINT` (Ctrl+C) or `SIGTERM` to the running **server executable**.

1. Stop accepting new TCP connections.
2. Keep existing connections usable throughout the configurable grace period (default: 3 seconds).
3. At the deadline, signal cancellation to unfinished payment processors; they attempt to reply with `RESPONSE|REJECTED|Cancelled` within a one-second write deadline.
4. Release idle or incomplete socket reads, close connections after handlers return, and wait for handlers to finish.

If every client connection closes before the deadline, shutdown finishes immediately instead of waiting out the grace period.

## Test

```bash
go test ./...
go test -race ./...
```

The tests cover protocol validation, delay boundaries (including end to end over TCP), frame size limits, connection reuse, concurrency, completion within grace, cancellation at expiry, and partial/idle requests.

## Scope and assumptions

See [DECISIONS.md](DECISIONS.md) for wire-format assumptions, shutdown semantics, design trade-offs, and known limitations. Metrics, tracing, deployment infrastructure, and advanced slow-client protection are intentionally outside scope.

## Logging

The simulator uses Go's standard-library `log/slog` with structured key/value fields.
At the default INFO level, server startup, the shutdown request, and the final stop are logged.
Unexpected connection read/write errors, such as an oversized frame or a reset connection, are logged at WARN; ordinary client EOF and shutdown-triggered read deadlines are not treated as errors.
