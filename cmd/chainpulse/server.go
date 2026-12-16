package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// serverShutdownTimeout bounds how long watch waits for requests in flight
// when it stops.
const serverShutdownTimeout = 5 * time.Second

// httpServer serves watch's metrics, REST API or both.
type httpServer struct {
	server   *http.Server
	listener net.Listener
}

// startHTTPServer listens on addr and serves handler in the background.
// Listening happens before it returns, so a bad address is reported at once,
// as a problem with flag.
func startHTTPServer(flag, addr string, handler http.Handler) (*httpServer, error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", flag, err)
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
	}

	// Serve returns ErrServerClosed after shutdown. Any other error only
	// stops requests; watch's checks and terminal output carry on.
	go func() { _ = server.Serve(listener) }()

	return &httpServer{server: server, listener: listener}, nil
}

// url returns the address of path on the server.
func (s *httpServer) url(path string) string {
	return "http://" + s.listener.Addr().String() + path
}

// shutdown stops the server, waiting briefly for requests in flight.
func (s *httpServer) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), serverShutdownTimeout)
	defer cancel()

	_ = s.server.Shutdown(ctx)
}
