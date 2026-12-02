package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const maxOutputSize = 32768 // 32 KB output cap

// formatError formats an error into a JSON string for MCP error responses.
func formatError(err error) string {
	data, _ := json.Marshal(map[string]string{"error": err.Error()})
	return string(data)
}

// shellDoubleQuote wraps s in double quotes, escaping characters that are
// special inside a shell double-quoted string: backslash, ", $, backtick.
func shellDoubleQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, `$`, `\$`)
	s = strings.ReplaceAll(s, "`", "\\`")
	return `"` + s + `"`
}

// mcpErr creates an MCP error result.
func mcpErr(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: formatError(err)},
		},
		IsError: true,
	}
}

// sshListTargets lists all configured SSH targets.
func sshListTargets(ctx context.Context, req *mcp.CallToolRequest, input listTargetsInput, pm *SSHPoolManager, cfg *Config) (*mcp.CallToolResult, listTargetsOutput, error) {
	names := cfg.TargetNames()
	targets := make([]TargetInfo, 0, len(names))
	for _, name := range names {
		tc := cfg.Targets[name]
		targets = append(targets, TargetInfo{Name: name, Description: tc.Description})
	}
	return nil, listTargetsOutput{Targets: targets}, nil
}

// sshExecuteBash executes a bash command on a remote host.
func sshExecuteBash(ctx context.Context, req *mcp.CallToolRequest, input executeBashInput, pm *SSHPoolManager, cfg *Config) (*mcp.CallToolResult, executeBashOutput, error) {
	target, err := cfg.GetTarget(input.TargetName)
	if err != nil {
		return mcpErr(err), executeBashOutput{}, nil
	}

	client, err := pm.GetClientWithRetry(ctx, target.Name)
	if err != nil {
		return mcpErr(fmt.Errorf("connection to %q: %w", target.Name, err)), executeBashOutput{}, nil
	}

	session, err := client.NewSession()
	if err != nil {
		return mcpErr(fmt.Errorf("create session: %w", err)), executeBashOutput{}, nil
	}
	defer func() { _ = session.Close() }()

	// Wrap command for process-group isolation using setsid.
	wrappedCmd := "setsid bash -c " + shellDoubleQuote(input.Command)

	var stdoutBuf, stderrBuf bytes.Buffer
	session.Stdout = &stdoutBuf
	session.Stderr = &stderrBuf

	// Watch context for timeout enforcement.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				_ = session.Signal(ssh.SIGTERM)
				time.Sleep(100 * time.Millisecond)
				_ = session.Signal(ssh.SIGKILL)
			}
		case <-done:
		}
	}()

	start := time.Now()
	waitErr := session.Run(wrappedCmd)
	duration := time.Since(start).Microseconds()

	// Determine return code and timeout status.
	returnCode := 0
	timedOut := ctx.Err() == context.DeadlineExceeded
	switch e := waitErr.(type) {
	case nil:
		returnCode = 0
	case *ssh.ExitError:
		returnCode = e.ExitStatus()
	default:
		if !timedOut {
			return mcpErr(fmt.Errorf("execute on %q: %w", target.Name, waitErr)), executeBashOutput{}, nil
		}
		returnCode = -1
	}

	// Apply compression and truncation.
	compressedOut := compressOutput(stdoutBuf.String())
	compressedErr := compressOutput(stderrBuf.String())

	finalOut, outTrunc := truncateOutput(compressedOut, maxOutputSize)
	finalErr, errTrunc := truncateOutput(compressedErr, maxOutputSize)

	return nil, executeBashOutput{
		Stdout:     finalOut,
		Stderr:     finalErr,
		ReturnCode: returnCode,
		TimedOut:   timedOut,
		Truncated:  outTrunc || errTrunc,
		Duration:   duration,
	}, nil
}

// sshCopyToRemote copies a local file or directory to the remote host via SFTP.
func sshCopyToRemote(ctx context.Context, req *mcp.CallToolRequest, input copyToRemoteInput, pm *SSHPoolManager, cfg *Config) (*mcp.CallToolResult, copyResultOutput, error) {
	target, err := cfg.GetTarget(input.TargetName)
	if err != nil {
		return mcpErr(err), copyResultOutput{}, nil
	}

	// Validate local path before opening SFTP (fail fast).
	localInfo, err := os.Stat(input.LocalPath)
	if err != nil {
		return mcpErr(fmt.Errorf("local path: %w", err)), copyResultOutput{}, nil
	}

	client, err := pm.GetClientWithRetry(ctx, target.Name)
	if err != nil {
		return mcpErr(fmt.Errorf("connection to %q: %w", target.Name, err)), copyResultOutput{}, nil
	}

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		return mcpErr(fmt.Errorf("sftp open: %w", err)), copyResultOutput{}, nil
	}
	defer func() { _ = sftpClient.Close() }()

	var filesCopied int
	var bytesCopied int64

	if localInfo.IsDir() {
		err = filepath.Walk(input.LocalPath, func(path string, info os.FileInfo, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if info.IsDir() {
				rel, _ := filepath.Rel(input.LocalPath, path)
				if rel == "." {
					rel = ""
				}
				remoteDir := filepath.Join(input.RemotePath, rel)
				if err := sftpClient.MkdirAll(remoteDir); err != nil {
					return fmt.Errorf("mkdir %s: %w", remoteDir, err)
				}
				return nil
			}
			rel, _ := filepath.Rel(input.LocalPath, path)
			remoteFile := filepath.Join(input.RemotePath, rel)
			if err := copyFileSftp(sftpClient, path, remoteFile); err != nil {
				return err
			}
			filesCopied++
			bytesCopied += info.Size()
			return nil
		})
	} else {
		remoteDir := filepath.Dir(input.RemotePath)
		if err := sftpClient.MkdirAll(remoteDir); err != nil {
			return mcpErr(fmt.Errorf("mkdir %s: %w", remoteDir, err)), copyResultOutput{}, nil
		}
		if err := copyFileSftp(sftpClient, input.LocalPath, input.RemotePath); err != nil {
			return mcpErr(fmt.Errorf("copy file: %w", err)), copyResultOutput{}, nil
		}
		filesCopied = 1
		bytesCopied = localInfo.Size()
	}

	if err != nil {
		return mcpErr(err), copyResultOutput{}, nil
	}
	return nil, copyResultOutput{Success: true, FilesCopied: filesCopied, BytesCopied: bytesCopied}, nil
}

// sshCopyToLocal copies a remote file or directory to the local filesystem via SFTP.
func sshCopyToLocal(ctx context.Context, req *mcp.CallToolRequest, input copyToLocalInput, pm *SSHPoolManager, cfg *Config) (*mcp.CallToolResult, copyResultOutput, error) {
	target, err := cfg.GetTarget(input.TargetName)
	if err != nil {
		return mcpErr(err), copyResultOutput{}, nil
	}

	client, err := pm.GetClientWithRetry(ctx, target.Name)
	if err != nil {
		return mcpErr(fmt.Errorf("connection to %q: %w", target.Name, err)), copyResultOutput{}, nil
	}

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		return mcpErr(fmt.Errorf("sftp open: %w", err)), copyResultOutput{}, nil
	}
	defer func() { _ = sftpClient.Close() }()

	remoteInfo, err := sftpClient.Stat(input.RemotePath)
	if err != nil {
		return mcpErr(fmt.Errorf("remote stat %q: %w", input.RemotePath, err)), copyResultOutput{}, nil
	}

	var filesCopied int
	var bytesCopied int64

	if remoteInfo.IsDir() {
		err = walkRemoteDirCopy(sftpClient, input.RemotePath, input.LocalPath, &filesCopied, &bytesCopied)
	} else {
		localDir := filepath.Dir(input.LocalPath)
		if err := os.MkdirAll(localDir, 0o755); err != nil {
			return mcpErr(fmt.Errorf("mkdir local: %w", err)), copyResultOutput{}, nil
		}
		if err := copyFileFromSftp(sftpClient, input.RemotePath, input.LocalPath); err != nil {
			return mcpErr(fmt.Errorf("copy file: %w", err)), copyResultOutput{}, nil
		}
		filesCopied = 1
		bytesCopied = remoteInfo.Size()
	}

	if err != nil {
		return mcpErr(err), copyResultOutput{}, nil
	}
	return nil, copyResultOutput{Success: true, FilesCopied: filesCopied, BytesCopied: bytesCopied}, nil
}

// sshSyncToRemote syncs a local directory to the remote using timestamp comparison.
func sshSyncToRemote(ctx context.Context, req *mcp.CallToolRequest, input syncToRemoteInput, pm *SSHPoolManager, cfg *Config) (*mcp.CallToolResult, syncResultOutput, error) {
	target, err := cfg.GetTarget(input.TargetName)
	if err != nil {
		return mcpErr(err), syncResultOutput{}, nil
	}

	client, err := pm.GetClientWithRetry(ctx, target.Name)
	if err != nil {
		return mcpErr(fmt.Errorf("connection to %q: %w", target.Name, err)), syncResultOutput{}, nil
	}

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		return mcpErr(fmt.Errorf("sftp open: %w", err)), syncResultOutput{}, nil
	}
	defer func() { _ = sftpClient.Close() }()

	// Walk local directory, collect file modtimes.
	localFiles := make(map[string]time.Time)
	err = filepath.Walk(input.LocalDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(input.LocalDir, path)
		localFiles[rel] = truncateToSecond(info.ModTime())
		return nil
	})
	if err != nil {
		return mcpErr(fmt.Errorf("walk local dir: %w", err)), syncResultOutput{}, nil
	}

	// Walk remote directory, collect file modtimes.
	remoteFiles, err := walkRemoteDirTimes(sftpClient, input.RemoteDir)
	if err != nil {
		// Remote dir may not exist yet; that's fine, treat as empty.
		if _, statErr := sftpClient.Stat(input.RemoteDir); statErr != nil {
			remoteFiles = make(map[string]time.Time)
		} else {
			return mcpErr(fmt.Errorf("walk remote dir: %w", err)), syncResultOutput{}, nil
		}
	}

	filesSynced := 0
	filesUnchanged := 0
	for rel, localMod := range localFiles {
		remoteMod, exists := remoteFiles[rel]
		if !exists || localMod.After(remoteMod) {
			remoteFile := filepath.Join(input.RemoteDir, rel)
			remoteDir := filepath.Dir(remoteFile)
			if err := sftpClient.MkdirAll(remoteDir); err != nil {
				return mcpErr(fmt.Errorf("mkdir %s: %w", remoteDir, err)), syncResultOutput{}, nil
			}
			localFile := filepath.Join(input.LocalDir, rel)
			if err := copyFileSftp(sftpClient, localFile, remoteFile); err != nil {
				return mcpErr(fmt.Errorf("sync file %s: %w", rel, err)), syncResultOutput{}, nil
			}
			filesSynced++
		} else {
			filesUnchanged++
		}
	}

	return nil, syncResultOutput{Success: true, FilesSynced: filesSynced, FilesUnchanged: filesUnchanged}, nil
}

// sshSyncToLocal syncs a remote directory to local using timestamp comparison.
func sshSyncToLocal(ctx context.Context, req *mcp.CallToolRequest, input syncToLocalInput, pm *SSHPoolManager, cfg *Config) (*mcp.CallToolResult, syncResultOutput, error) {
	target, err := cfg.GetTarget(input.TargetName)
	if err != nil {
		return mcpErr(err), syncResultOutput{}, nil
	}

	client, err := pm.GetClientWithRetry(ctx, target.Name)
	if err != nil {
		return mcpErr(fmt.Errorf("connection to %q: %w", target.Name, err)), syncResultOutput{}, nil
	}

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		return mcpErr(fmt.Errorf("sftp open: %w", err)), syncResultOutput{}, nil
	}
	defer func() { _ = sftpClient.Close() }()

	// Walk remote directory, collect file modtimes.
	remoteFiles, err := walkRemoteDirTimes(sftpClient, input.RemoteDir)
	if err != nil {
		// Remote dir may not exist; treat as empty.
		if _, statErr := sftpClient.Stat(input.RemoteDir); statErr != nil {
			remoteFiles = make(map[string]time.Time)
		} else {
			return mcpErr(fmt.Errorf("walk remote dir: %w", err)), syncResultOutput{}, nil
		}
	}

	// Walk local directory, collect file modtimes.
	localFiles := make(map[string]time.Time)
	err = filepath.Walk(input.LocalDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if info.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(input.LocalDir, path)
		localFiles[rel] = truncateToSecond(info.ModTime())
		return nil
	})
	if err != nil {
		// Local dir may not exist yet; that's fine.
		if _, statErr := os.Stat(input.LocalDir); statErr != nil {
			localFiles = make(map[string]time.Time)
		} else {
			return mcpErr(fmt.Errorf("walk local dir: %w", err)), syncResultOutput{}, nil
		}
	}

	filesSynced := 0
	filesUnchanged := 0
	for rel, remoteMod := range remoteFiles {
		localMod, exists := localFiles[rel]
		if !exists || remoteMod.After(localMod) {
			localFile := filepath.Join(input.LocalDir, rel)
			localDir := filepath.Dir(localFile)
			if err := os.MkdirAll(localDir, 0o755); err != nil {
				return mcpErr(fmt.Errorf("mkdir %s: %w", localDir, err)), syncResultOutput{}, nil
			}
			remoteFile := filepath.Join(input.RemoteDir, rel)
			if err := copyFileFromSftp(sftpClient, remoteFile, localFile); err != nil {
				return mcpErr(fmt.Errorf("sync file %s: %w", rel, err)), syncResultOutput{}, nil
			}
			filesSynced++
		} else {
			filesUnchanged++
		}
	}

	return nil, syncResultOutput{Success: true, FilesSynced: filesSynced, FilesUnchanged: filesUnchanged}, nil
}
