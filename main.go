// Package main is the entry point for the mcp-ssh server.
//
// It wires together the configuration loader, the SSH connection pool manager
// and the six MCP tool handlers into a standard MCP server that speaks the
// JSON-RPC 2.0 protocol over stdio. The pattern mirrors the sibling
// mcp_postgresql project: load config, lazily create the pool, register tools
// via closures that inject the pool and config, then run the stdio server with
// graceful shutdown on SIGINT/SIGTERM.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	// Load and validate configuration.
	cfg, err := LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}

	// Create a cancellable context that drives both the server and the
	// graceful-shutdown path.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Initialize the SSH pool manager. This is lazy: no connections are made
	// at startup, so the constructor does not return an error.
	pm := NewSSHPoolManager(cfg)
	defer pm.Close()

	// Create the MCP server.
	server := mcp.NewServer(
		&mcp.Implementation{Name: "mcp-ssh", Version: version},
		nil,
	)

	// Register tools using closures to inject pm and cfg.
	mcp.AddTool(server, &mcp.Tool{
		Name:        "ssh_list_targets",
		Description: "List all configured SSH targets and their descriptions.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input listTargetsInput) (*mcp.CallToolResult, listTargetsOutput, error) {
		return sshListTargets(ctx, req, input, pm, cfg)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "ssh_execute_bash",
		Description: "Execute a bash command on a remote SSH target. The command is executed via 'bash -c' on the remote host (Linux). Pass a valid shell command string — shell features like pipes, redirects, single/double quotes, and variable expansion are all supported. Use absolute paths. For multi-step commands, chain with ';' or '&&'. Returns stdout, stderr, return_code, timed_out, truncated, and duration (ms).",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input executeBashInput) (*mcp.CallToolResult, executeBashOutput, error) {
		return sshExecuteBash(ctx, req, input, pm, cfg)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "ssh_copy_to_remote",
		Description: "Copy a local file or directory to a remote SSH target via SFTP.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input copyToRemoteInput) (*mcp.CallToolResult, copyResultOutput, error) {
		return sshCopyToRemote(ctx, req, input, pm, cfg)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "ssh_copy_to_local",
		Description: "Copy a remote file or directory from an SSH target to local filesystem via SFTP.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input copyToLocalInput) (*mcp.CallToolResult, copyResultOutput, error) {
		return sshCopyToLocal(ctx, req, input, pm, cfg)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "ssh_sync_to_remote",
		Description: "Sync a local directory to a remote SSH target using timestamp-based delta transfer.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input syncToRemoteInput) (*mcp.CallToolResult, syncResultOutput, error) {
		return sshSyncToRemote(ctx, req, input, pm, cfg)
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "ssh_sync_to_local",
		Description: "Sync a remote directory from an SSH target to local filesystem using timestamp-based delta transfer.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, input syncToLocalInput) (*mcp.CallToolResult, syncResultOutput, error) {
		return sshSyncToLocal(ctx, req, input, pm, cfg)
	})

	// Handle graceful shutdown: on SIGINT/SIGTERM cancel the context so the
	// server stops reading stdin and Run returns.
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigChan
		log.Println("Shutting down...")
		cancel()
	}()

	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		log.Fatalf("Server error: %v", err)
	}

	log.Println("MCP SSH server stopped")
}
