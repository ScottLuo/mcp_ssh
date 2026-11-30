# SSH MCP Server

## Overview

`mcp-ssh` is a [Model Context Protocol](https://modelcontextprotocol.io) (MCP)
server written in Go that gives LLM agents secure, abstracted remote execution
capabilities over SSH. It speaks the MCP protocol (JSON-RPC 2.0) over **stdio**
and exposes six tools for listing targets, executing bash commands, and copying
or synchronizing files to and from remote hosts.

All SSH connection details (host, user, password, port) are hidden behind a
`target_name` abstraction. The server maintains an internal SSH connection pool
so repeated tool calls do not pay the cost of re-dialing.

## Features

- **6 tools**: list targets, execute bash, copy to/from remote, sync to/from remote.
- **Connection pooling** with lazy load, health check, and auto-reconnect (a dead
  connection is detected before use and rebuilt transparently, with one retry).
- **Output compression and truncation** for `ssh_execute_bash`: detects and
  compresses `go test -v`, `grep`/`rg`, and path-list output; stdout/stderr are
  capped at 32 KB with an `[output truncated]` marker.
- **Timeout enforcement** with process-group isolation: on a context deadline the
  remote process group receives `SIGTERM`, then `SIGKILL` after 100 ms, so no
  orphaned children are left behind.
- **Structured bash result**: `stdout`, `stderr`, `return_code`, `timed_out`,
  `truncated`, `duration` (microseconds).
- **SFTP-based file transfers** with recursive directory support.
- **Timestamp-based incremental sync** in both directions (only newer or missing
  files are transferred).

## Tools

| Tool | Parameters | Description |
| :--- | :--- | :--- |
| `ssh_list_targets` | *(none)* | List all configured SSH targets and their descriptions. |
| `ssh_execute_bash` | `target_name`, `command` | Execute a bash command on the remote host; returns `stdout`, `stderr`, `return_code`, `timed_out`, `truncated`, `duration`. |
| `ssh_copy_to_remote` | `target_name`, `local_path`, `remote_path` | Copy a local file or directory to the remote host via SFTP. |
| `ssh_copy_to_local` | `target_name`, `remote_path`, `local_path` | Copy a remote file or directory to the local filesystem via SFTP. |
| `ssh_sync_to_remote` | `target_name`, `local_dir`, `remote_dir` | Sync a local directory to the remote host using timestamp-based delta transfer. |
| `ssh_sync_to_local` | `target_name`, `remote_dir`, `local_dir` | Sync a remote directory to the local filesystem using timestamp-based delta transfer. |

### Tool result shapes

- `ssh_execute_bash` → `{ "stdout", "stderr", "return_code", "timed_out", "truncated", "duration" }`
  A non-zero `return_code` is reported in the result (not as an MCP error), so
  the LLM can still see `stdout`/`stderr`.
- `ssh_copy_to_remote` / `ssh_copy_to_local` → `{ "success", "files_copied", "bytes_copied" }`
- `ssh_sync_to_remote` / `ssh_sync_to_local` → `{ "success", "files_synced", "files_unchanged" }`
- `ssh_list_targets` → `{ "targets": [ { "name", "description" } ] }`

## Configuration

All runtime configuration is read from environment variables at startup. If a
required variable is missing or malformed, the server prints an error to stderr
and exits with a non-zero status.

### `SSH_TARGETS`

A JSON object mapping **target names** to **descriptions**. Descriptions are
free-form text that helps the LLM understand each target's purpose.

```bash
export SSH_TARGETS='{"vm1": "Primary development VM", "vm2": "Production database server"}'
```

### `SSH_<TARGET>_HOST`

One variable per target, where `<TARGET>` is the target name **uppercased**.
Format:

```
username:password@hostname:port
```

Rules:

- If `port` is omitted, **22** is used by default.
- The password is URL-decoded (`url.QueryUnescape`), so special characters may
  be percent-encoded (e.g. `@` → `%40`).
- The split on `@` happens at the **last** `@`; the split between user and
  password happens at the **first** `:`; the split between host and port happens
  at the **last** `:`.

```bash
# For target "vm1"
export SSH_VM1_HOST='root:pass123@192.168.1.100:22'
# For target "vm2" (default port 22, URL-encoded password with a colon)
export SSH_VM2_HOST='deployer:sec%3Aret@prod.example.com'
```

## Build

Build a static, dynamically-independent binary for `linux/amd64` (compatible
with Alpine 3 containers):

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "-X main.version=<version>" -o mcp-ssh .
```

A local build (for development/smoke testing on the host):

```bash
go build -o mcp-ssh .
```

## CI/CD Packaging

Package the release artifacts — the compiled binary and the runtime contract
`tool.yaml`:

```bash
tar -czf mcp-ssh-<version>-linux-amd64.tar.gz mcp-ssh tool.yaml
```

Notes:

- The binary is a static binary (`CGO_ENABLED=0`), so it runs in an Alpine 3
  container without libc dependencies.
- The release package contains exactly two files: the `mcp-ssh` binary and
  `tool.yaml`.
- Ensure the binary has execute permission before packaging.

### Automated Release (GitHub Actions)

An automated workflow (`.github/workflows/release.yml`) is triggered on every
push to the `main` branch. It:

1. Determines the next release version by inspecting the last semver tag
   (starts at `v0.1.0` if no tag exists, then increments the patch component).
2. Builds a static `linux/amd64` binary with the version injected via
   `-ldflags`.
3. Packages the binary and `tool.yaml` into a `.tar.gz` release asset.
4. Creates a GitHub Release tagged with the computed version.

No manual intervention is required — every merge to `main` produces a new
release automatically.

## Testing

```bash
# Unit tests (no network, no external services)
go test -tags=unit -v ./... --timeout 30s

# Integration tests (fully in-process SSH server, no external daemon needed)
go test -tags=integration -v ./... --timeout 60s
```

Both test suites use in-process SSH servers, so no external daemon or container
is required. The integration suite exercises real command execution and real SFTP
file transfers end-to-end.

## Usage Example (Smoke Test)

Start the server with a single target pointing at a reachable SSH host:

```bash
export SSH_TARGETS='{"testvm": "Test VM"}'
export SSH_TESTVM_HOST='root:testpass@localhost:22'
./mcp-ssh
```

The server reads JSON-RPC requests from stdin and writes responses to stdout.
Send an `initialize` request, then call a tool:

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"smoke","version":"0.0.1"}}}
```

```json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ssh_list_targets","arguments":{}}}
```

```json
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"ssh_execute_bash","arguments":{"target_name":"testvm","command":"echo hello"}}}
```

## Project Structure

| File | Description |
| :--- | :--- |
| `main.go` | Entry point: loads config, creates the pool, registers the 6 MCP tools, runs the stdio server, handles graceful shutdown. |
| `config.go` | Parses and validates `SSH_TARGETS` and `SSH_<TARGET>_HOST` environment variables. |
| `config_test.go` | Unit tests for config loading and credential-string parsing (`//go:build unit`). |
| `pool.go` | SSH connection pool manager: lazy load, health check, auto-reconnect, concurrency safety. |
| `pool_test.go` | Unit tests for the pool against an in-memory SSH server (`//go:build unit`). |
| `tools.go` | The six MCP tool handlers (list, execute, copy, sync). |
| `tools_compress.go` | Output compression and 32 KB truncation helpers for `ssh_execute_bash`. |
| `tools_sftp.go` | SFTP transfer helpers: file copy, remote directory walk, modtime comparison. |
| `tools_test.go` | Unit tests for tool handlers and compression helpers (`//go:build unit`). |
| `integration_ssh_server.go` | Full-featured in-process SSH server (exec + SFTP) used by integration tests. |
| `integration_test.go` | End-to-end integration tests (`//go:build integration`). |
| `types.go` | Shared data structures: target config, tool inputs/outputs, result types. |
| `types_test.go` | Unit tests for the shared types (`//go:build unit`). |
| `version.go` | Build version variable, injectable via `-ldflags "-X main.version=<v>"`. |
| `version_test.go` | Unit test for the version default. |
| `tool.yaml` | MCP runtime contract (language, entrypoint, env, timeout). |
| `go.mod` / `go.sum` | Go module definition and dependency checksums. |
| `.github/workflows/release.yml` | Automated GitHub Actions release workflow (triggered on push to `main`). |
| `PROJECT_CONSTRAINTS.md` | Technical constraints and specifications (do not modify). |
