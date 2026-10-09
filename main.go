package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const (
	listenAddress = ":8080"
	shutdownGrace = 3 * time.Second
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	listener, err := net.Listen("tcp", listenAddress)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", listenAddress, err)
	}

	server := NewServer(listener)

	serveErr := make(chan error, 1)

	go func() {
		serveErr <- server.Serve()
	}()

	slog.Info("server listening", "address", listener.Addr().String())

	select {
	case <-ctx.Done():
		slog.Info("shutdown requested", "grace", shutdownGrace)

		server.Shutdown(shutdownGrace)

		if err := <-serveErr; err != nil {
			return fmt.Errorf("serve after shutdown: %w", err)
		}

		slog.Info("server stopped")
		return nil

	case err := <-serveErr:
		// An unexpected serving exit still needs cleanup.
		server.Shutdown(shutdownGrace)
		return fmt.Errorf("serve: %w", err)
	}
}
