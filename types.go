// Package main defines the shared data structures for the mcp-ssh server.
//
// All cross-module types (target configuration, tool inputs and outputs)
// live in this single file so that config.go, pool.go, tools.go and main.go
// can reference them without creating import cycles. The package is a flat
// single-package layout (package main) per PROJECT_CONSTRAINTS.md.
package main

// SSHTargetConfig holds the configuration for a single SSH target.
//
// These fields are populated from the SSH_<TARGET>_HOST environment variable
// and are internal to the server. They intentionally carry no JSON tags
// because they are never serialized directly to MCP clients.
type SSHTargetConfig struct {
	Name        string
	Description string
	User        string
	Password    string
	Host        string
	Port        int
}

// Config holds all runtime configuration loaded from environment variables.
type Config struct {
	Targets map[string]*SSHTargetConfig
}

// TargetInfo describes a single target (for list_targets output).
type TargetInfo struct {
	Name        string `json:"name" jsonschema:"The target name"`
	Description string `json:"description" jsonschema:"The target description"`
}

// Tool input structs.

// listTargetsInput is the (empty) input for the ssh_list_targets tool.
type listTargetsInput struct{}

// executeBashInput is the input for the ssh_execute_bash tool.
type executeBashInput struct {
	TargetName string `json:"target_name" jsonschema:"The name of the SSH target"`
	Command    string `json:"command" jsonschema:"The bash command to execute"`
}

// copyToRemoteInput is the input for the ssh_copy_to_remote tool.
type copyToRemoteInput struct {
	TargetName string `json:"target_name"`
	LocalPath  string `json:"local_path"`
	RemotePath string `json:"remote_path"`
}

// copyToLocalInput is the input for the ssh_copy_to_local tool.
type copyToLocalInput struct {
	TargetName string `json:"target_name"`
	RemotePath string `json:"remote_path"`
	LocalPath  string `json:"local_path"`
}

// syncToRemoteInput is the input for the ssh_sync_to_remote tool.
type syncToRemoteInput struct {
	TargetName string `json:"target_name"`
	LocalDir   string `json:"local_dir"`
	RemoteDir  string `json:"remote_dir"`
}

// syncToLocalInput is the input for the ssh_sync_to_local tool.
type syncToLocalInput struct {
	TargetName string `json:"target_name"`
	RemoteDir  string `json:"remote_dir"`
	LocalDir   string `json:"local_dir"`
}

// Tool output structs.

// listTargetsOutput is the output for the ssh_list_targets tool.
type listTargetsOutput struct {
	Targets []TargetInfo `json:"targets"`
}

// executeBashOutput is the structured result for the ssh_execute_bash tool.
//
// It follows the structured result described in Issue #1 Comment 2: the
// richer format (stdout, stderr, return_code, timed_out, truncated,
// duration) replaces the simpler exit_code/success pair. Duration is
// expressed in microseconds.
type executeBashOutput struct {
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	ReturnCode int    `json:"return_code"`
	TimedOut   bool   `json:"timed_out"`
	Truncated  bool   `json:"truncated"`
	Duration   int64  `json:"duration"` // microseconds
}

// copyResultOutput is the output for the ssh_copy_to_remote /
// ssh_copy_to_local tools.
type copyResultOutput struct {
	Success     bool  `json:"success"`
	FilesCopied int   `json:"files_copied"`
	BytesCopied int64 `json:"bytes_copied"`
}

// syncResultOutput is the output for the ssh_sync_to_remote /
// ssh_sync_to_local tools.
type syncResultOutput struct {
	Success        bool `json:"success"`
	FilesSynced    int  `json:"files_synced"`
	FilesUnchanged int  `json:"files_unchanged"`
}
