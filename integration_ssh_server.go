//go:build integration

// This file provides a full-featured in-process SSH server used by the
// integration tests. Unlike the minimal server in pool_test.go (which only
// services channel requests to keep the pool alive), this server implements
// the two capabilities the tools actually rely on:
//
//   - "exec": runs the command via `bash -c`, captures stdout/stderr, honours
//     SIGTERM/SIGKILL signals, and reports the exit status.
//   - "subsystem" == "sftp": serves the real local filesystem over SFTP using
//     github.com/pkg/sftp's server API.
//
// This lets the integration tests exercise real SSH command execution and real
// SFTP file transfers against an in-process server, with no external daemon or
// container required.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// integSSHServer is a full-featured in-process SSH server supporting exec and
// the sftp subsystem.
type integSSHServer struct {
	ln        net.Listener
	hostKey   ssh.Signer
	mu        sync.Mutex
	conns     []*ssh.ServerConn
	connCount atomic.Int32
	closed    atomic.Bool
}

// setupIntegration starts the in-process SSH server and returns the shared test
// fixtures: the server, its address, a config and a pool manager pointing at it.
func setupIntegration(t *testing.T) (srv *integSSHServer, addr string, cfg *Config, pm *SSHPoolManager) {
	t.Helper()

	srv, addr = newIntegSSHServer(t)

	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}
	cfg = &Config{
		Targets: map[string]*SSHTargetConfig{
			"itest": {
				Name:        "itest",
				Description: "Integration test VM",
				User:        "testuser",
				Password:    "testpass",
				Host:        host,
				Port:        p,
			},
		},
	}
	pm = NewSSHPoolManager(cfg)
	t.Cleanup(func() {
		pm.Close()
		srv.Close()
	})
	return
}

// newIntegSSHServer builds and starts the server, returning it and its listen
// address.
func newIntegSSHServer(t *testing.T) (*integSSHServer, string) {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate host key: %v", err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("create signer: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	srv := &integSSHServer{ln: ln, hostKey: signer}
	go srv.acceptLoop()
	t.Cleanup(func() { srv.Close() })
	return srv, ln.Addr().String()
}

// connCountInt returns the number of accepted connections so far.
func (s *integSSHServer) connCountInt() int32 { return s.connCount.Load() }

func (s *integSSHServer) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return // listener closed
		}
		go s.handleConn(conn)
	}
}

func (s *integSSHServer) handleConn(conn net.Conn) {
	serverCfg := &ssh.ServerConfig{}
	serverCfg.AddHostKey(s.hostKey)
	serverCfg.PasswordCallback = func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
		if c.User() == "testuser" && string(pass) == "testpass" {
			return &ssh.Permissions{}, nil
		}
		return nil, errors.New("bad credentials")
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

	// Accept new channels (sessions) and dispatch exec / sftp / other.
	go func() {
		for newCh := range chans {
			go s.handleSession(newCh)
		}
	}()

	s.mu.Lock()
	s.conns = append(s.conns, ncc)
	s.mu.Unlock()
	s.connCount.Add(1)
}

// handleSession runs an accepted channel until it is closed. It distinguishes
// exec (run a command), sftp (serve the filesystem), and everything else (the
// pool health-check NewSession/Close path), replying to "exec"/"subsystem"
// requests with want-reply.
//
// The exec command is run in its own goroutine so that, when it finishes, the
// goroutine can send "exit-status" and close the channel. Closing the channel
// is what unblocks the client's session.Wait(); if we instead waited for the
// channel-request loop to drain first, we'd deadlock (the client only closes
// the channel after receiving exit-status).
func (s *integSSHServer) handleSession(nc ssh.NewChannel) {
	channel, chReqs, err := nc.Accept()
	if err != nil {
		return
	}
	defer func() { _ = channel.Close() }()

	// Track the exec command so the "signal" handler can send it signals.
	var cmdMu sync.Mutex
	var execCmd *exec.Cmd
	var cmdOnce sync.Once

	for req := range chReqs {
		switch req.Type {
		case "exec":
			var msg struct {
				Command string
			}
			if err := ssh.Unmarshal(req.Payload, &msg); err != nil {
				if req.WantReply {
					_ = req.Reply(false, nil)
				}
				continue
			}
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			cmdOnce.Do(func() {
				go s.runExec(channel, msg.Command, &cmdMu, &execCmd)
			})
		case "subsystem":
			var msg struct {
				Subsystem string
			}
			_ = ssh.Unmarshal(req.Payload, &msg)
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			if msg.Subsystem == "sftp" {
				if serv, err := sftp.NewServer(channel); err == nil {
					_ = serv.Serve()
				}
				// Close the channel after the SFTP session is done so the
				// client's recv goroutine can unblock and Close() can complete.
				_ = channel.Close()
				return
			}
		case "signal":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			var msg struct {
				Signal string
			}
			_ = ssh.Unmarshal(req.Payload, &msg)
			cmdMu.Lock()
			c := execCmd
			cmdMu.Unlock()
			if c == nil || c.Process == nil {
				break
			}
			_ = c.Process.Signal(mapSignal(msg.Signal))
		default:
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		}
	}
}

// runExec runs the given command, streaming stdout to the channel's main data
// stream and stderr to the extended-data stream, then reports the exit status
// and closes the channel.
func (s *integSSHServer) runExec(channel ssh.Channel, command string, cmdMu *sync.Mutex, execCmd **exec.Cmd) {
	cmd := exec.Command("bash", "-c", command)
	cmd.Stdout = channel       // main data stream
	cmd.Stderr = channel.Stderr() // extended data stream
	if err := cmd.Start(); err != nil {
		sendExitStatus(channel, 127)
		_ = channel.Close()
		return
	}

	cmdMu.Lock()
	*execCmd = cmd
	cmdMu.Unlock()

	err := cmd.Wait()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	sendExitStatus(channel, uint32(code))
	_ = channel.Close()
}

// sendExitStatus sends an exit-status channel request with the given code and
// closes the write side of the data stream.
func sendExitStatus(ch ssh.Channel, code uint32) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct {
		Status uint32
	}{Status: code}))
	_ = ch.CloseWrite()
}

// mapSignal maps an SSH signal name to a Go syscall.Signal.
func mapSignal(name string) syscall.Signal {
	switch name {
	case "KILL":
		return syscall.SIGKILL
	case "HUP":
		return syscall.SIGHUP
	case "INT":
		return syscall.SIGINT
	default:
		return syscall.SIGTERM
	}
}

// closeOne closes the first tracked server connection, simulating a network
// drop for the client.
func (s *integSSHServer) closeOne() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.conns) > 0 {
		_ = s.conns[0].Close()
		s.conns = s.conns[1:]
	}
}

// Close closes the listener and all active server connections. Safe to call
// multiple times.
func (s *integSSHServer) Close() {
	if !s.closed.CompareAndSwap(false, true) {
		return
	}
	_ = s.ln.Close()
	s.mu.Lock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
	s.mu.Unlock()
}
