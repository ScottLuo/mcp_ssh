//go:build integration

// End-to-end integration tests for the mcp-ssh tools. They run against the
// in-process SSH server defined in integration_ssh_server.go, which supports
// both real command execution ("exec") and SFTP file transfers.
package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// ---- Test cases ----

func TestIntegration_ListTargets(t *testing.T) {
	srv, _, cfg, pm := setupIntegration(t)
	defer srv.Close()
	_, out, err := sshListTargets(context.Background(), nil, listTargetsInput{}, pm, cfg)
	if err != nil {
		t.Fatalf("sshListTargets: %v", err)
	}
	if len(out.Targets) != 1 {
		t.Fatalf("expected 1 target, got %d", len(out.Targets))
	}
	if out.Targets[0].Name != "itest" || out.Targets[0].Description != "Integration test VM" {
		t.Fatalf("unexpected target: %+v", out.Targets[0])
	}
}

func TestIntegration_ExecuteBash_Echo(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	_, out, err := sshExecuteBash(context.Background(), nil,
		executeBashInput{TargetName: "itest", Command: "echo hello"}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash: %v", err)
	}
	if out.Stdout != "hello\n" {
		t.Errorf("stdout = %q, want %q", out.Stdout, "hello\n")
	}
	if out.ReturnCode != 0 {
		t.Errorf("return_code = %d, want 0", out.ReturnCode)
	}
	if out.TimedOut {
		t.Errorf("timed_out = true, want false")
	}
}

func TestIntegration_ExecuteBash_ExitCode(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	_, out, err := sshExecuteBash(context.Background(), nil,
		executeBashInput{TargetName: "itest", Command: "exit 42"}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash: %v", err)
	}
	if out.ReturnCode != 42 {
		t.Errorf("return_code = %d, want 42", out.ReturnCode)
	}
	if out.TimedOut {
		t.Errorf("timed_out = true, want false")
	}
}

func TestIntegration_ExecuteBash_Timeout(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, out, err := sshExecuteBash(ctx, nil,
		executeBashInput{TargetName: "itest", Command: "sleep 10"}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash: %v", err)
	}
	if !out.TimedOut {
		t.Errorf("timed_out = false, want true")
	}
}

func TestIntegration_ExecuteBash_StderrCapture(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	_, out, err := sshExecuteBash(context.Background(), nil,
		executeBashInput{TargetName: "itest", Command: `echo "err msg" >&2`}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash: %v", err)
	}
	if out.Stderr != "err msg\n" {
		t.Errorf("stderr = %q, want %q", out.Stderr, "err msg\n")
	}
	if out.Stdout != "" {
		t.Errorf("stdout = %q, want empty", out.Stdout)
	}
	if out.ReturnCode != 0 {
		t.Errorf("return_code = %d, want 0", out.ReturnCode)
	}
}

func TestIntegration_ExecuteBash_OutputCompression(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	// Simulate go test -v style output (echo lines avoid inner-quoted %s pitfalls
	// under the tool's setsid bash -c wrapper).
	_, out, err := sshExecuteBash(context.Background(), nil,
		executeBashInput{
			TargetName: "itest",
			Command: "echo \"=== RUN TestFoo\"; echo \"--- PASS: TestFoo (0.00s)\"; echo \"=== RUN TestBar\"; echo \"--- PASS: TestBar (0.00s)\"; echo \"=== RUN TestBaz\"; echo \"--- FAIL: TestBaz (0.00s)\"; echo FAIL",
		}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash: %v", err)
	}
	if out.Stdout == "" {
		t.Fatal("stdout is empty, want compressed output")
	}
	// FAIL detail must be preserved.
	if !strings.Contains(out.Stdout, "FAIL: TestBaz") {
		t.Errorf("compressed output lost FAIL detail: %q", out.Stdout)
	}
}

func TestIntegration_ExecuteBash_SpecialChars(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	_, out, err := sshExecuteBash(context.Background(), nil,
		executeBashInput{TargetName: "itest", Command: `echo "abc" | tr 'a-z' 'A-Z'`}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash: %v", err)
	}
	if out.Stdout != "ABC\n" {
		t.Errorf("stdout = %q, want %q", out.Stdout, "ABC\n")
	}
}

func TestIntegration_ExecuteBash_MultipleCommands(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	_, out, err := sshExecuteBash(context.Background(), nil,
		executeBashInput{TargetName: "itest", Command: "echo one; echo two"}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash: %v", err)
	}
	if out.Stdout != "one\ntwo\n" {
		t.Errorf("stdout = %q, want %q", out.Stdout, "one\ntwo\n")
	}
	if out.ReturnCode != 0 {
		t.Errorf("return_code = %d, want 0", out.ReturnCode)
	}
}

func TestIntegration_ExecuteBash_OutputTruncation(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	// Produce 40000 'A' characters (> 32KB cap) that are not detected as any
	// of the compressible output formats.
	_, out, err := sshExecuteBash(context.Background(), nil,
		executeBashInput{TargetName: "itest", Command: "head -c 40000 /dev/zero | tr '\\0' 'A'"}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash: %v", err)
	}
	if !out.Truncated {
		t.Errorf("truncated = false, want true")
	}
	// The truncated output should be bounded near the cap plus the marker.
	if len(out.Stdout) > maxOutputSize+100 {
		t.Errorf("stdout len %d exceeds cap+marker", len(out.Stdout))
	}
	if !strings.HasSuffix(out.Stdout, "[output truncated]") {
		t.Errorf("stdout does not end with truncation marker, len=%d", len(out.Stdout))
	}
}

func TestIntegration_CopyToRemote(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	local := t.TempDir() + "/src.txt"
	if err := os.WriteFile(local, []byte("hello world"), 0o644); err != nil {
		t.Fatalf("write local: %v", err)
	}
	remote := t.TempDir() + "/remote.txt"
	_, out, err := sshCopyToRemote(context.Background(), nil,
		copyToRemoteInput{TargetName: "itest", LocalPath: local, RemotePath: remote}, pm, cfg)
	if err != nil {
		t.Fatalf("sshCopyToRemote: %v", err)
	}
	if !out.Success || out.FilesCopied != 1 {
		t.Fatalf("copy result: %+v", out)
	}
	data, err := os.ReadFile(remote)
	if err != nil {
		t.Fatalf("read remote: %v", err)
	}
	if string(data) != "hello world" {
		t.Errorf("remote content = %q, want %q", data, "hello world")
	}
}

func TestIntegration_CopyToLocal(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	remote := t.TempDir() + "/src.txt"
	if err := os.WriteFile(remote, []byte("remote content"), 0o644); err != nil {
		t.Fatalf("write remote: %v", err)
	}
	local := t.TempDir() + "/dst.txt"
	_, out, err := sshCopyToLocal(context.Background(), nil,
		copyToLocalInput{TargetName: "itest", RemotePath: remote, LocalPath: local}, pm, cfg)
	if err != nil {
		t.Fatalf("sshCopyToLocal: %v", err)
	}
	if !out.Success || out.FilesCopied != 1 {
		t.Fatalf("copy result: %+v", out)
	}
	data, err := os.ReadFile(local)
	if err != nil {
		t.Fatalf("read local: %v", err)
	}
	if string(data) != "remote content" {
		t.Errorf("local content = %q, want %q", data, "remote content")
	}
}

func TestIntegration_CopyDirectory(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	localRoot := t.TempDir()
	// Build a small nested tree with 3 files.
	files := map[string]string{
		"a.txt":          "A",
		"sub/b.txt":      "B",
		"sub/deep/c.txt": "C",
	}
	for rel, content := range files {
		full := localRoot + "/" + rel
		if err := os.MkdirAll(parentDir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	remoteRoot := t.TempDir() + "/copied"
	_, out, err := sshCopyToRemote(context.Background(), nil,
		copyToRemoteInput{TargetName: "itest", LocalPath: localRoot, RemotePath: remoteRoot}, pm, cfg)
	if err != nil {
		t.Fatalf("sshCopyToRemote: %v", err)
	}
	if !out.Success || out.FilesCopied != 3 {
		t.Fatalf("copy result: %+v (want 3 files)", out)
	}
	for rel, want := range files {
		got, err := os.ReadFile(remoteRoot + "/" + rel)
		if err != nil {
			t.Errorf("missing remote %q: %v", rel, err)
			continue
		}
		if string(got) != want {
			t.Errorf("remote %q = %q, want %q", rel, got, want)
		}
	}
}

func TestIntegration_SyncToRemote(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	localDir := t.TempDir()
	remoteDir := t.TempDir() + "/synced"
	for _, name := range []string{"f1.txt", "f2.txt", "f3.txt"} {
		if err := os.WriteFile(localDir+"/"+name, []byte("v1-"+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Initial sync: all 3 files should transfer.
	_, out, err := sshSyncToRemote(context.Background(), nil,
		syncToRemoteInput{TargetName: "itest", LocalDir: localDir, RemoteDir: remoteDir}, pm, cfg)
	if err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	if !out.Success || out.FilesSynced != 3 || out.FilesUnchanged != 0 {
		t.Fatalf("initial sync result: %+v (want 3 synced, 0 unchanged)", out)
	}

	// Modify one file and make it strictly newer, then re-sync.
	if err := os.WriteFile(localDir+"/f2.txt", []byte("v2-f2.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	newer := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(localDir+"/f2.txt", newer, newer)

	_, out2, err := sshSyncToRemote(context.Background(), nil,
		syncToRemoteInput{TargetName: "itest", LocalDir: localDir, RemoteDir: remoteDir}, pm, cfg)
	if err != nil {
		t.Fatalf("incremental sync: %v", err)
	}
	if out2.FilesSynced != 1 || out2.FilesUnchanged != 2 {
		t.Fatalf("incremental sync result: %+v (want 1 synced, 2 unchanged)", out2)
	}
	if got, _ := os.ReadFile(remoteDir + "/f2.txt"); string(got) != "v2-f2.txt" {
		t.Errorf("remote f2 = %q, want v2-f2.txt", got)
	}
}

func TestIntegration_SyncToLocal(t *testing.T) {
	_, _, cfg, pm := setupIntegration(t)
	remoteDir := t.TempDir()
	for _, name := range []string{"r1.txt", "r2.txt"} {
		if err := os.WriteFile(remoteDir+"/"+name, []byte("rv1-"+name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	localDir := t.TempDir() + "/localsync"

	// Initial sync: all 2 files should transfer to local.
	_, out, err := sshSyncToLocal(context.Background(), nil,
		syncToLocalInput{TargetName: "itest", RemoteDir: remoteDir, LocalDir: localDir}, pm, cfg)
	if err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	if !out.Success || out.FilesSynced != 2 || out.FilesUnchanged != 0 {
		t.Fatalf("initial sync result: %+v (want 2 synced)", out)
	}

	// Modify one remote file to be newer and re-sync.
	if err := os.WriteFile(remoteDir+"/r1.txt", []byte("rv2-r1.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	newer := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(remoteDir+"/r1.txt", newer, newer)

	_, out2, err := sshSyncToLocal(context.Background(), nil,
		syncToLocalInput{TargetName: "itest", RemoteDir: remoteDir, LocalDir: localDir}, pm, cfg)
	if err != nil {
		t.Fatalf("incremental sync: %v", err)
	}
	if out2.FilesSynced != 1 || out2.FilesUnchanged != 1 {
		t.Fatalf("incremental sync result: %+v (want 1 synced, 1 unchanged)", out2)
	}
	if got, _ := os.ReadFile(localDir + "/r1.txt"); string(got) != "rv2-r1.txt" {
		t.Errorf("local r1 = %q, want rv2-r1.txt", got)
	}
}

func TestIntegration_AutoReconnect(t *testing.T) {
	srv, _, cfg, pm := setupIntegration(t)
	// Establish a connection.
	if _, out, err := sshExecuteBash(context.Background(), nil,
		executeBashInput{TargetName: "itest", Command: "echo 1"}, pm, cfg); err != nil {
		t.Fatalf("first exec: %v", err)
	} else if out.ReturnCode != 0 {
		t.Fatalf("first exec rc=%d", out.ReturnCode)
	}

	// Drop the underlying server-side connection to simulate a network failure.
	srv.closeOne()

	// The next call should transparently reconnect.
	_, out, err := sshExecuteBash(context.Background(), nil,
		executeBashInput{TargetName: "itest", Command: "echo reconnected"}, pm, cfg)
	if err != nil {
		t.Fatalf("reconnect exec: %v", err)
	}
	if out.Stdout != "reconnected\n" {
		t.Errorf("stdout = %q, want reconnected", out.Stdout)
	}
}

func TestIntegration_ConnectionPoolReused(t *testing.T) {
	srv, _, cfg, pm := setupIntegration(t)
	before := srv.connCountInt()
	for i := 0; i < 5; i++ {
		_, out, err := sshExecuteBash(context.Background(), nil,
			executeBashInput{TargetName: "itest", Command: "echo hi"}, pm, cfg)
		if err != nil {
			t.Fatalf("exec %d: %v", i, err)
		}
		if out.ReturnCode != 0 {
			t.Fatalf("exec %d rc=%d", i, out.ReturnCode)
		}
	}
	after := srv.connCountInt()
	if after-before != 1 {
		t.Errorf("expected exactly 1 new connection for 5 calls, got %d", after-before)
	}
}

// parentDir returns the directory portion of a file path.
func parentDir(p string) string {
	i := strings.LastIndex(p, "/")
	if i <= 0 {
		return "."
	}
	return p[:i]
}
