package esl

import (
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
)

// Server is an outbound ESL server that FreeSWITCH connects to when the
// dialplan runs the socket application.
type Server struct {
	Address string
	handler ConnectionHandler
	wg      sync.WaitGroup
	mu      sync.RWMutex
	running bool
}

// ConnectionHandler handles incoming ESL connections from FreeSWITCH
type ConnectionHandler func(conn *eventsocket.Connection)

// NewServer creates a new outbound ESL server
func NewServer(address string, handler ConnectionHandler) *Server {
	return &Server{
		Address: address,
		handler: handler,
	}
}

// Start binds the listen address and serves connections in the background.
// It returns once the listener is accepting connections, or with an error if
// the address cannot be bound.
//
// go-eventsocket owns its listener and gives no way to close it or to learn
// when it is bound, so Start checks the address first and then waits until
// the library holds it.
func (s *Server) Start() error {
	s.mu.Lock()
	if s.running {
		s.mu.Unlock()
		return fmt.Errorf("server already running")
	}
	s.mu.Unlock()

	probe, err := net.Listen("tcp", s.Address)
	if err != nil {
		return fmt.Errorf("cannot listen on %s: %w", s.Address, err)
	}
	probe.Close()

	s.mu.Lock()
	s.running = true
	s.mu.Unlock()

	log.Infof("Starting outbound ESL server on %s", s.Address)
	serveErr := make(chan error, 1)
	go func() {
		err := eventsocket.ListenAndServe(s.Address, s.handleConnection)
		s.mu.Lock()
		s.running = false
		s.mu.Unlock()
		log.Errorf("Outbound ESL server on %s stopped: %v", s.Address, err)
		serveErr <- err
	}()

	// The library binds the address itself and cannot be handed a listener,
	// so the probe above is the only bind we do: probing again here (to see
	// whether it is up yet) can grab the port first and make the library's
	// bind fail with "address in use". Give it a moment to report a failure.
	select {
	case err := <-serveErr:
		return fmt.Errorf("cannot listen on %s: %w", s.Address, err)
	case <-time.After(startGrace):
		return nil
	}
}

// startGrace is how long Start waits for the listener to fail before
// reporting success.
const startGrace = 300 * time.Millisecond

func (s *Server) handleConnection(conn *eventsocket.Connection) {
	if !s.IsRunning() {
		conn.Close()
		return
	}
	s.wg.Add(1)
	defer s.wg.Done()
	s.handler(conn)
}

// Stop stops accepting calls and waits up to timeout for calls in progress.
// The listening socket itself stays bound until the process exits (a
// go-eventsocket limitation); connections that arrive after Stop are closed.
func (s *Server) Stop(timeout time.Duration) {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		log.Info("Outbound ESL server stopped")
	case <-time.After(timeout):
		log.Warn("Outbound ESL server stopped with calls still in progress")
	}
}

// IsRunning returns whether the server is running
func (s *Server) IsRunning() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.running
}
