//go:build unit

package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/crypto/ssh"
)

// testSSHServer is a minimal in-process SSH server for unit testing.
type testSSHServer struct {
	ln        net.Listener
	hostKey   ssh.Signer
	mu        sync.Mutex
	conns     []*ssh.ServerConn
	connCount atomic.Int32
	closed    atomic.Bool
}

func setupTestSSHServer(t *testing.T) (*testSSHServer, string) {
	t.Helper()

	// Generate an Ed25519 host key.
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("failed to generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("failed to create signer: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("failed to listen: %v", err)
	}

	srv := &testSSHServer{ln: ln, hostKey: signer}
	go srv.acceptLoop()
	t.Cleanup(func() { srv.Close() })

	return srv, ln.Addr().String()
}

// acceptLoop accepts TCP connections and dispatches each to handleConn
// in its own goroutine so that the loop can keep accepting.
func (s *testSSHServer) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return // listener closed
		}
		go s.handleConn(conn)
	}
}

// handleConn performs the SSH handshake and starts background goroutines
// to service channel and global requests. It returns after registering
// the connection.
func (s *testSSHServer) handleConn(conn net.Conn) {
	serverCfg := &ssh.ServerConfig{}
	serverCfg.AddHostKey(s.hostKey)
	serverCfg.PasswordCallback = func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
		if c.User() == "testuser" && string(pass) == "testpass" {
			return &ssh.Permissions{}, nil
		}
		return nil, fmt.Errorf("bad credentials")
	}

	ncc, chans, reqs, err := ssh.NewServerConn(conn, serverCfg)
	if err != nil {
		_ = conn.Close()
		return
	}

	// Service global requests (keepalive, etc.).
	go func() {
		for req := range reqs {
			_ = req.Reply(true, nil)
		}
	}()

	// Accept new channels (sessions) and service their requests.
	go func() {
		for newCh := range chans {
			channel, chReqs, err := newCh.Accept()
			if err != nil {
				return
			}
			_ = channel
			go func() {
				for req := range chReqs {
					_ = req.Reply(true, nil)
				}
			}()
		}
	}()

	s.mu.Lock()
	s.conns = append(s.conns, ncc)
	s.mu.Unlock()
	s.connCount.Add(1)
}

func (s *testSSHServer) closeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
}

// Close closes the listener and all active server connections.
// Safe to call multiple times.
func (s *testSSHServer) Close() {
	if !s.closed.CompareAndSwap(false, true) {
		return
	}
	_ = s.ln.Close()
	s.closeAll()
}

// closeOne closes the first tracked server connection, simulating a
// network drop for the client.
func (s *testSSHServer) closeOne() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.conns) > 0 {
		_ = s.conns[0].Close()
		s.conns = s.conns[1:]
	}
}

func newTestConfig(addr string, targetNames ...string) *Config {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		panic("invalid test addr: " + addr)
	}
	port, _ := strconv.Atoi(portStr)
	cfg := &Config{
		Targets: make(map[string]*SSHTargetConfig),
	}
	for _, name := range targetNames {
		cfg.Targets[name] = &SSHTargetConfig{
			Name:        name,
			Description: "test target " + name,
			User:        "testuser",
			Password:    "testpass",
			Host:        host,
			Port:        port,
		}
	}
	return cfg
}

func TestNewSSHPoolManager(t *testing.T) {
	_, addr := setupTestSSHServer(t)
	cfg := newTestConfig(addr, "vm1")
	pm := NewSSHPoolManager(cfg)

	if pm == nil {
		t.Fatal("NewSSHPoolManager returned nil")
	}
	if len(pm.clients) != 0 {
		t.Errorf("expected empty clients map, got %d entries", len(pm.clients))
	}
	if pm.config != cfg {
		t.Error("config pointer not set correctly")
	}
}

func TestGetClient_LazyLoad(t *testing.T) {
	srv, addr := setupTestSSHServer(t)
	cfg := newTestConfig(addr, "vm1")
	pm := NewSSHPoolManager(cfg)
	defer pm.Close()

	ctx := context.Background()
	client1, err := pm.GetClient(ctx, "vm1")
	if err != nil {
		t.Fatalf("first GetClient failed: %v", err)
	}
	if client1 == nil {
		t.Fatal("first GetClient returned nil client")
	}

	// Second call should return the same cached client.
	client2, err := pm.GetClient(ctx, "vm1")
	if err != nil {
		t.Fatalf("second GetClient failed: %v", err)
	}
	if client1 != client2 {
		t.Error("expected same client pointer on second call")
	}

	// Server should have accepted exactly one connection.
	if got := srv.connCount.Load(); got != 1 {
		t.Errorf("expected 1 connection, got %d", got)
	}
}

func TestGetClient_UnknownTarget(t *testing.T) {
	_, addr := setupTestSSHServer(t)
	cfg := newTestConfig(addr, "vm1")
	pm := NewSSHPoolManager(cfg)
	defer pm.Close()

	_, err := pm.GetClient(context.Background(), "ghost")
	if err == nil {
		t.Fatal("expected error for unknown target")
	}
	if !strings.Contains(err.Error(), "ghost") {
		t.Errorf("error should mention target name, got: %q", err)
	}
}

func TestIsClientAlive_Live(t *testing.T) {
	_, addr := setupTestSSHServer(t)
	cfg := newTestConfig(addr, "vm1")
	pm := NewSSHPoolManager(cfg)
	defer pm.Close()

	client, err := pm.GetClient(context.Background(), "vm1")
	if err != nil {
		t.Fatalf("GetClient failed: %v", err)
	}
	if !isClientAlive(client) {
		t.Error("expected alive=true for live connection")
	}
}

func TestIsClientAlive_Closed(t *testing.T) {
	_, addr := setupTestSSHServer(t)
	cfg := newTestConfig(addr, "vm1")
	pm := NewSSHPoolManager(cfg)
	defer pm.Close()

	client, err := pm.GetClient(context.Background(), "vm1")
	if err != nil {
		t.Fatalf("GetClient failed: %v", err)
	}
	_ = client.Close()
	if isClientAlive(client) {
		t.Error("expected alive=false for closed connection")
	}
}

func TestIsClientAlive_Nil(t *testing.T) {
	if isClientAlive(nil) {
		t.Error("expected alive=false for nil client")
	}
}

func TestGetClientWithRetry_Reconnect(t *testing.T) {
	srv, addr := setupTestSSHServer(t)
	cfg := newTestConfig(addr, "vm1")
	pm := NewSSHPoolManager(cfg)
	defer pm.Close()

	ctx := context.Background()
	client1, err := pm.GetClient(ctx, "vm1")
	if err != nil {
		t.Fatalf("initial GetClient failed: %v", err)
	}

	// Force-close the server-side connection.
	srv.closeOne()

	// The cached client is now dead. GetClientWithRetry should reconnect.
	client2, err := pm.GetClientWithRetry(ctx, "vm1")
	if err != nil {
		t.Fatalf("GetClientWithRetry failed: %v", err)
	}
	if client2 == client1 {
		t.Error("expected new client after reconnect")
	}
	if !isClientAlive(client2) {
		t.Error("new client should be alive")
	}

	// Server should have accepted 2 connections total.
	if got := srv.connCount.Load(); got != 2 {
		t.Errorf("expected 2 connections, got %d", got)
	}
}

func TestClose_AllConnections(t *testing.T) {
	_, addr := setupTestSSHServer(t)
	cfg := newTestConfig(addr, "vm1", "vm2")
	pm := NewSSHPoolManager(cfg)

	ctx := context.Background()
	if _, err := pm.GetClient(ctx, "vm1"); err != nil {
		t.Fatalf("GetClient vm1: %v", err)
	}
	if _, err := pm.GetClient(ctx, "vm2"); err != nil {
		t.Fatalf("GetClient vm2: %v", err)
	}

	pm.Close()

	if len(pm.clients) != 0 {
		t.Errorf("expected 0 clients after Close, got %d", len(pm.clients))
	}
}

func TestClose_MultipleCalls(t *testing.T) {
	_, addr := setupTestSSHServer(t)
	cfg := newTestConfig(addr, "vm1")
	pm := NewSSHPoolManager(cfg)

	ctx := context.Background()
	_, _ = pm.GetClient(ctx, "vm1")

	pm.Close()
	pm.Close() // should not panic
}

func TestConcurrency_ParallelGetClient(t *testing.T) {
	srv, addr := setupTestSSHServer(t)
	cfg := newTestConfig(addr, "vm1")
	pm := NewSSHPoolManager(cfg)
	defer pm.Close()

	ctx := context.Background()
	const n = 10
	results := make([]*ssh.Client, n)
	errs := make([]error, n)
	var wg sync.WaitGroup

	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = pm.GetClient(ctx, "vm1")
		}(i)
	}
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: GetClient failed: %v", i, err)
		}
	}

	// All goroutines should have received the same client.
	for i := 1; i < n; i++ {
		if results[i] != results[0] {
			t.Errorf("goroutine %d got a different client than goroutine 0", i)
		}
	}

	// Server should have accepted exactly one connection.
	if got := srv.connCount.Load(); got != 1 {
		t.Errorf("expected 1 connection, got %d", got)
	}
}
