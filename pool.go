package main

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

const dialTimeout = 10 * time.Second

// SSHPoolManager manages SSH connections with lazy loading and auto-reconnect.
//
// Concurrency model:
//   - sync.RWMutex protects the clients map.
//   - Read lock for fast-path lookups (existing live connection).
//   - Write lock when establishing a new connection or closing a stale one.
//   - Each tool handler acquires a *ssh.Client and creates a new *ssh.Session
//     per operation; sessions are always closed via defer session.Close().
type SSHPoolManager struct {
	mu      sync.RWMutex
	clients map[string]*ssh.Client
	config  *Config
}

// NewSSHPoolManager creates a new pool manager. No connections are
// established at startup (lazy loading).
func NewSSHPoolManager(cfg *Config) *SSHPoolManager {
	return &SSHPoolManager{
		clients: make(map[string]*ssh.Client, len(cfg.Targets)),
		config:  cfg,
	}
}

// GetClient returns a live SSH client for the given target, establishing one
// if needed.
func (pm *SSHPoolManager) GetClient(ctx context.Context, targetName string) (*ssh.Client, error) {
	// Fast path: read lock, check for a live cached client.
	pm.mu.RLock()
	if client, ok := pm.clients[targetName]; ok {
		if isClientAlive(client) {
			pm.mu.RUnlock()
			return client, nil
		}
	}
	pm.mu.RUnlock()

	// Slow path: write lock, double-check, then establish.
	pm.mu.Lock()
	defer pm.mu.Unlock()

	// Double-check: another goroutine may have established it while we waited.
	if client, ok := pm.clients[targetName]; ok {
		if isClientAlive(client) {
			return client, nil
		}
		// Close the stale client before replacing it.
		_ = client.Close()
	}

	target, err := pm.config.GetTarget(targetName)
	if err != nil {
		return nil, fmt.Errorf("ssh pool: %w", err)
	}

	client, err := establishSSHConnection(ctx, target)
	if err != nil {
		return nil, fmt.Errorf("ssh pool: %w", err)
	}

	pm.clients[targetName] = client
	return client, nil
}

// GetClientWithRetry is the recommended entry point for tool handlers.
// On failure, closes the stale connection and retries once.
func (pm *SSHPoolManager) GetClientWithRetry(ctx context.Context, targetName string) (*ssh.Client, error) {
	client, err := pm.GetClient(ctx, targetName)
	if err == nil {
		return client, nil
	}

	// Close any stale client before retrying.
	pm.mu.Lock()
	if stale, ok := pm.clients[targetName]; ok {
		_ = stale.Close()
		delete(pm.clients, targetName)
	}
	pm.mu.Unlock()

	client, err = pm.GetClient(ctx, targetName)
	if err != nil {
		return nil, fmt.Errorf("ssh connection to target %q: %w", targetName, err)
	}
	return client, nil
}

// establishSSHConnection creates a new SSH connection to the target.
func establishSSHConnection(ctx context.Context, target *SSHTargetConfig) (*ssh.Client, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()

	addr := fmt.Sprintf("%s:%d", target.Host, target.Port)

	// Use net.Dialer with context for timeout-aware TCP dial.
	dialer := &net.Dialer{Timeout: dialTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("ssh dial %s: %w", addr, err)
	}

	sshCfg := &ssh.ClientConfig{
		User:            target.User,
		Auth:            []ssh.AuthMethod{ssh.Password(target.Password)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	}

	// Perform the SSH handshake.
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, sshCfg)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("ssh handshake %s: %w", addr, err)
	}

	client := ssh.NewClient(sshConn, chans, reqs)
	return client, nil
}

// isClientAlive checks whether an SSH client is still usable.
func isClientAlive(client *ssh.Client) bool {
	if client == nil {
		return false
	}
	session, err := client.NewSession()
	if err != nil {
		return false
	}
	_ = session.Close()
	return true
}

// Close closes all active SSH connections. Safe to call multiple times.
func (pm *SSHPoolManager) Close() {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	for name, client := range pm.clients {
		_ = client.Close()
		delete(pm.clients, name)
	}
}
