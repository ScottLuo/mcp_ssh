//go:build unit

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkg/sftp"
)

// TestCopyToRemote_SingleFile tests copying a single file to remote.
func TestCopyToRemote_SingleFile(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	tmpDir := t.TempDir()
	localFile := filepath.Join(tmpDir, "testfile.txt")
	content := []byte("hello sftp")
	if err := os.WriteFile(localFile, content, 0o644); err != nil {
		t.Fatalf("write local file: %v", err)
	}

	remotePath := "/tmp/sftp_unit_test_file.txt"

	_, out, err := sshCopyToRemote(ctx, &mcp.CallToolRequest{}, copyToRemoteInput{
		TargetName: "utest",
		LocalPath:  localFile,
		RemotePath: remotePath,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshCopyToRemote returned error: %v", err)
	}
	if !out.Success {
		t.Error("success = false, want true")
	}
	if out.FilesCopied != 1 {
		t.Errorf("files_copied = %d, want 1", out.FilesCopied)
	}
	if out.BytesCopied != int64(len(content)) {
		t.Errorf("bytes_copied = %d, want %d", out.BytesCopied, len(content))
	}
}

// TestCopyToRemote_Directory tests copying a directory tree to remote.
func TestCopyToRemote_Directory(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	tmpDir := t.TempDir()
	srcDir := filepath.Join(tmpDir, "src")
	if err := os.MkdirAll(filepath.Join(srcDir, "sub1"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(srcDir, "sub2"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_ = os.WriteFile(filepath.Join(srcDir, "a.txt"), []byte("aaa"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "sub1", "b.txt"), []byte("bbb"), 0o644)
	_ = os.WriteFile(filepath.Join(srcDir, "sub2", "c.txt"), []byte("ccc"), 0o644)

	remoteDir := "/tmp/sftp_unit_test_dir"

	_, out, err := sshCopyToRemote(ctx, &mcp.CallToolRequest{}, copyToRemoteInput{
		TargetName: "utest",
		LocalPath:  srcDir,
		RemotePath: remoteDir,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshCopyToRemote returned error: %v", err)
	}
	if !out.Success {
		t.Error("success = false, want true")
	}
	if out.FilesCopied != 3 {
		t.Errorf("files_copied = %d, want 3", out.FilesCopied)
	}
}

// TestCopyToLocal_SingleFile tests copying a remote file to local.
func TestCopyToLocal_SingleFile(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	_, _, _ = sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    `echo "remote content" > /tmp/sftp_local_test.txt`,
	}, pm, cfg)

	tmpDir := t.TempDir()
	localPath := filepath.Join(tmpDir, "downloaded.txt")

	_, out, err := sshCopyToLocal(ctx, &mcp.CallToolRequest{}, copyToLocalInput{
		TargetName: "utest",
		RemotePath: "/tmp/sftp_local_test.txt",
		LocalPath:  localPath,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshCopyToLocal returned error: %v", err)
	}
	if !out.Success {
		t.Error("success = false, want true")
	}
	if out.FilesCopied != 1 {
		t.Errorf("files_copied = %d, want 1", out.FilesCopied)
	}

	data, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("read local file: %v", err)
	}
	if string(data) != "remote content\n" {
		t.Errorf("local content = %q, want %q", string(data), "remote content\n")
	}
}

// TestCopyToLocal_Directory tests copying a remote directory to local.
func TestCopyToLocal_Directory(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	_, _, _ = sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    "mkdir -p /tmp/sftp_dir_test/sub && echo 'x' > /tmp/sftp_dir_test/file1.txt && echo 'y' > /tmp/sftp_dir_test/sub/file2.txt",
	}, pm, cfg)

	tmpDir := t.TempDir()
	localDir := filepath.Join(tmpDir, "copied")

	_, out, err := sshCopyToLocal(ctx, &mcp.CallToolRequest{}, copyToLocalInput{
		TargetName: "utest",
		RemotePath: "/tmp/sftp_dir_test",
		LocalPath:  localDir,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshCopyToLocal returned error: %v", err)
	}
	if !out.Success {
		t.Error("success = false, want true")
	}
	if out.FilesCopied != 2 {
		t.Errorf("files_copied = %d, want 2", out.FilesCopied)
	}

	data1, err := os.ReadFile(filepath.Join(localDir, "file1.txt"))
	if err != nil {
		t.Fatalf("read file1: %v", err)
	}
	if string(data1) != "x\n" {
		t.Errorf("file1 content = %q, want %q", string(data1), "x\n")
	}
}

// TestSyncToRemote_Initial tests initial sync from local to remote.
func TestSyncToRemote_Initial(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	tmpDir := t.TempDir()
	localDir := filepath.Join(tmpDir, "sync_src")
	if err := os.MkdirAll(localDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_ = os.WriteFile(filepath.Join(localDir, "f1.txt"), []byte("one"), 0o644)
	_ = os.WriteFile(filepath.Join(localDir, "f2.txt"), []byte("two"), 0o644)
	_ = os.WriteFile(filepath.Join(localDir, "f3.txt"), []byte("three"), 0o644)

	remoteDir := "/tmp/sftp_sync_remote"

	_, out, err := sshSyncToRemote(ctx, &mcp.CallToolRequest{}, syncToRemoteInput{
		TargetName: "utest",
		LocalDir:   localDir,
		RemoteDir:  remoteDir,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshSyncToRemote returned error: %v", err)
	}
	if !out.Success {
		t.Error("success = false, want true")
	}
	if out.FilesSynced != 3 {
		t.Errorf("files_synced = %d, want 3", out.FilesSynced)
	}
	if out.FilesUnchanged != 0 {
		t.Errorf("files_unchanged = %d, want 0", out.FilesUnchanged)
	}
}

// TestSyncToLocal_Initial tests initial sync from remote to local.
func TestSyncToLocal_Initial(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	_, _, _ = sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    "mkdir -p /tmp/sftp_sync_local && echo 'alpha' > /tmp/sftp_sync_local/a.txt && echo 'beta' > /tmp/sftp_sync_local/b.txt",
	}, pm, cfg)

	tmpDir := t.TempDir()
	localDir := filepath.Join(tmpDir, "synced")

	_, out, err := sshSyncToLocal(ctx, &mcp.CallToolRequest{}, syncToLocalInput{
		TargetName: "utest",
		RemoteDir:  "/tmp/sftp_sync_local",
		LocalDir:   localDir,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshSyncToLocal returned error: %v", err)
	}
	if !out.Success {
		t.Error("success = false, want true")
	}
	if out.FilesSynced != 2 {
		t.Errorf("files_synced = %d, want 2", out.FilesSynced)
	}
	if out.FilesUnchanged != 0 {
		t.Errorf("files_unchanged = %d, want 0", out.FilesUnchanged)
	}
}

// TestCopyFileSftp_Direct tests the copyFileSftp helper directly.
func TestCopyFileSftp_Direct(t *testing.T) {
	_, _, pm := setupFullSSHServer(t)
	ctx := context.Background()

	client, err := pm.GetClientWithRetry(ctx, "utest")
	if err != nil {
		t.Fatalf("get client: %v", err)
	}

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		t.Fatalf("open sftp: %v", err)
	}
	defer func() { _ = sftpClient.Close() }()

	tmpDir := t.TempDir()
	localFile := filepath.Join(tmpDir, "direct_test.txt")
	content := []byte("direct sftp content")
	if err := os.WriteFile(localFile, content, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	remotePath := "/tmp/sftp_direct_test.txt"
	if err := copyFileSftp(sftpClient, localFile, remotePath); err != nil {
		t.Fatalf("copyFileSftp: %v", err)
	}

	remoteF, err := sftpClient.Open(remotePath)
	if err != nil {
		t.Fatalf("open remote: %v", err)
	}
	defer func() { _ = remoteF.Close() }()
	buf := make([]byte, 100)
	n, _ := remoteF.Read(buf)
	if string(buf[:n]) != string(content) {
		t.Errorf("remote content = %q, want %q", string(buf[:n]), string(content))
	}
}

// TestCopyFileFromSftp_Direct tests the copyFileFromSftp helper directly.
func TestCopyFileFromSftp_Direct(t *testing.T) {
	_, _, pm := setupFullSSHServer(t)
	ctx := context.Background()

	client, err := pm.GetClientWithRetry(ctx, "utest")
	if err != nil {
		t.Fatalf("get client: %v", err)
	}

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		t.Fatalf("open sftp: %v", err)
	}
	defer func() { _ = sftpClient.Close() }()

	remotePath := "/tmp/sftp_download_test.txt"
	remoteF, err := sftpClient.Create(remotePath)
	if err != nil {
		t.Fatalf("create remote: %v", err)
	}
	_, _ = remoteF.Write([]byte("download me"))
	_ = remoteF.Close()

	tmpDir := t.TempDir()
	localPath := filepath.Join(tmpDir, "downloaded_direct.txt")
	if err := copyFileFromSftp(sftpClient, remotePath, localPath); err != nil {
		t.Fatalf("copyFileFromSftp: %v", err)
	}

	data, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("read local: %v", err)
	}
	if string(data) != "download me" {
		t.Errorf("local content = %q, want %q", string(data), "download me")
	}
}

// TestWalkRemoteDirTimes tests the walkRemoteDirTimes helper.
func TestWalkRemoteDirTimes(t *testing.T) {
	_, _, pm := setupFullSSHServer(t)
	ctx := context.Background()

	client, err := pm.GetClientWithRetry(ctx, "utest")
	if err != nil {
		t.Fatalf("get client: %v", err)
	}

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		t.Fatalf("open sftp: %v", err)
	}
	defer func() { _ = sftpClient.Close() }()

	remoteDir := "/tmp/sftp_walk_test"
	_ = sftpClient.MkdirAll(remoteDir)
	for _, name := range []string{"fileA.txt", "fileB.txt"} {
		f, err := sftpClient.Create(filepath.Join(remoteDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		_, _ = f.Write([]byte("x"))
		_ = f.Close()
	}

	times, err := walkRemoteDirTimes(sftpClient, remoteDir)
	if err != nil {
		t.Fatalf("walkRemoteDirTimes: %v", err)
	}
	if len(times) != 2 {
		t.Errorf("got %d files, want 2", len(times))
	}
	if _, ok := times["fileA.txt"]; !ok {
		t.Error("missing fileA.txt in walk results")
	}
}

// TestWalkRemoteDirCopy tests the walkRemoteDirCopy helper.
func TestWalkRemoteDirCopy(t *testing.T) {
	_, _, pm := setupFullSSHServer(t)
	ctx := context.Background()

	client, err := pm.GetClientWithRetry(ctx, "utest")
	if err != nil {
		t.Fatalf("get client: %v", err)
	}

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		t.Fatalf("open sftp: %v", err)
	}
	defer func() { _ = sftpClient.Close() }()

	remoteDir := "/tmp/sftp_walk_copy"
	_ = sftpClient.MkdirAll(remoteDir)
	for _, name := range []string{"a.txt", "b.txt"} {
		f, err := sftpClient.Create(filepath.Join(remoteDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		_, _ = f.Write([]byte("content-" + name))
		_ = f.Close()
	}

	tmpDir := t.TempDir()
	localDir := filepath.Join(tmpDir, "walked")
	var filesCopied int
	var bytesCopied int64
	if err := walkRemoteDirCopy(sftpClient, remoteDir, localDir, &filesCopied, &bytesCopied); err != nil {
		t.Fatalf("walkRemoteDirCopy: %v", err)
	}
	if filesCopied != 2 {
		t.Errorf("files_copied = %d, want 2", filesCopied)
	}

	data, err := os.ReadFile(filepath.Join(localDir, "a.txt"))
	if err != nil {
		t.Fatalf("read a.txt: %v", err)
	}
	if string(data) != "content-a.txt" {
		t.Errorf("a.txt = %q, want %q", string(data), "content-a.txt")
	}
}

// TestTruncateToSecond verifies truncateToSecond behaviour.
func TestTruncateToSecond(t *testing.T) {
	now := time.Now()
	truncated := truncateToSecond(now)
	if !truncated.Equal(now.Truncate(time.Second)) {
		t.Error("truncateToSecond did not produce expected result")
	}
}
