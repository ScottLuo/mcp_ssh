//go:build unit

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

// fullSSHServer is a full-featured in-process SSH server for unit tests that
// supports both the "exec" channel request (running real shell commands) and
// the "sftp" subsystem. It mirrors integration_ssh_server.go but lives under
// the unit build tag so tool handler success-path tests can run without the
// integration tag.
type fullSSHServer struct {
	ln        net.Listener
	hostKey   ssh.Signer
	mu        sync.Mutex
	conns     []*ssh.ServerConn
	connCount atomic.Int32
	closed    atomic.Bool
}

// setupFullSSHServer starts the server and returns a Config + pool manager
// pointing at it, with a single target named "utest".
func setupFullSSHServer(t *testing.T) (addr string, cfg *Config, pm *SSHPoolManager) {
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

	srv := &fullSSHServer{ln: ln, hostKey: signer}
	go srv.acceptLoop()
	t.Cleanup(func() { srv.Close() })

	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split addr: %v", err)
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		t.Fatalf("parse port: %v", err)
	}

	cfg = &Config{
		Targets: map[string]*SSHTargetConfig{
			"utest": {
				Name:        "utest",
				Description: "unit test target",
				User:        "testuser",
				Password:    "testpass",
				Host:        host,
				Port:        p,
			},
		},
	}
	pm = NewSSHPoolManager(cfg)
	t.Cleanup(func() { pm.Close() })

	return ln.Addr().String(), cfg, pm
}

func (s *fullSSHServer) acceptLoop() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handleConn(conn)
	}
}

func (s *fullSSHServer) handleConn(conn net.Conn) {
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

	go func() {
		for req := range reqs {
			_ = req.Reply(true, nil)
		}
	}()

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

func (s *fullSSHServer) handleSession(nc ssh.NewChannel) {
	channel, chReqs, err := nc.Accept()
	if err != nil {
		return
	}
	defer func() { _ = channel.Close() }()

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
			_ = c.Process.Signal(fullMapSignal(msg.Signal))
		default:
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		}
	}
}

func (s *fullSSHServer) runExec(channel ssh.Channel, command string, cmdMu *sync.Mutex, execCmd **exec.Cmd) {
	cmd := exec.Command("bash", "-c", command)
	cmd.Stdout = channel
	cmd.Stderr = channel.Stderr()
	if err := cmd.Start(); err != nil {
		fullSendExitStatus(channel, 127)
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
	fullSendExitStatus(channel, uint32(code))
	_ = channel.Close()
}

func fullSendExitStatus(ch ssh.Channel, code uint32) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct {
		Status uint32
	}{Status: code}))
	_ = ch.CloseWrite()
}

func fullMapSignal(name string) syscall.Signal {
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

// Close closes the listener and all active server connections. Safe to call
// multiple times.
func (s *fullSSHServer) Close() {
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
