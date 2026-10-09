package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

type Server struct {
	listener       net.Listener
	requestCtx     context.Context
	cancelRequests context.CancelFunc
	serveDone      chan struct{}
	wg             sync.WaitGroup
}

func NewServer(listener net.Listener) *Server {
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{
		listener:       listener,
		requestCtx:     ctx,
		cancelRequests: cancel,
		serveDone:      make(chan struct{}),
	}
}

func (s *Server) Serve() error {
	defer close(s.serveDone)
	for {
		conn, err := s.listener.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("accept connection: %w", err)
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			handleConnection(s.requestCtx, conn)
		}()
	}
}

func (s *Server) Shutdown(grace time.Duration) {
	timer := time.NewTimer(grace)
	defer timer.Stop()
	_ = s.listener.Close()
	<-s.serveDone

	handlersDone := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(handlersDone)
	}()

	select {
	case <-handlersDone:
		// Every connection closed before the deadline, so no request can still arrive.
	case <-timer.C:
		s.cancelRequests()
		<-handlersDone
	}
}
