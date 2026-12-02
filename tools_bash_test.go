//go:build unit

package main

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestExecuteBash_Success verifies that sshExecuteBash runs a command and
// returns the correct stdout, return code, and duration.
func TestExecuteBash_Success(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	_, out, err := sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    "echo hello world",
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash returned error: %v", err)
	}
	if out.Stdout != "hello world\n" {
		t.Errorf("stdout = %q, want %q", out.Stdout, "hello world\n")
	}
	if out.ReturnCode != 0 {
		t.Errorf("return code = %d, want 0", out.ReturnCode)
	}
	if out.TimedOut {
		t.Error("timed_out should be false")
	}
	if out.Duration <= 0 {
		t.Errorf("duration = %d, want > 0", out.Duration)
	}
}

// TestExecuteBash_ExitCode verifies that a non-zero exit code is returned in
// the result (not as an error).
func TestExecuteBash_ExitCode(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	_, out, err := sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    "exit 42",
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash returned error: %v", err)
	}
	if out.ReturnCode != 42 {
		t.Errorf("return code = %d, want 42", out.ReturnCode)
	}
}

// TestExecuteBash_Stderr verifies stderr capture.
func TestExecuteBash_Stderr(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	_, out, err := sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    `echo "err msg" >&2`,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash returned error: %v", err)
	}
	if out.Stderr != "err msg\n" {
		t.Errorf("stderr = %q, want %q", out.Stderr, "err msg\n")
	}
	if out.Stdout != "" {
		t.Errorf("stdout = %q, want empty", out.Stdout)
	}
}

// TestExecuteBash_MultipleCommands verifies semicolon-separated commands.
func TestExecuteBash_MultipleCommands(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	_, out, err := sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    "echo one; echo two",
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash returned error: %v", err)
	}
	if out.Stdout != "one\ntwo\n" {
		t.Errorf("stdout = %q, want %q", out.Stdout, "one\ntwo\n")
	}
}

// TestExecuteBash_SpecialChars verifies commands with pipes and variables.
func TestExecuteBash_SpecialChars(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	_, out, err := sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    `echo "abc" | tr 'a-z' 'A-Z'`,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash returned error: %v", err)
	}
	if out.Stdout != "ABC\n" {
		t.Errorf("stdout = %q, want %q", out.Stdout, "ABC\n")
	}
}

// TestExecuteBash_SingleQuotesInGrep verifies that single quotes in grep
// patterns work correctly (the original bug: outer single-quote wrapping
// caused premature termination when the command contained single quotes).
func TestExecuteBash_SingleQuotesInGrep(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	_, out, err := sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    `echo "hello world" | grep 'hello'`,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash returned error: %v", err)
	}
	if out.Stdout != "hello world\n" {
		t.Errorf("stdout = %q, want %q", out.Stdout, "hello world\n")
	}
}

// TestExecuteBash_DollarAndBacktick verifies that $ and backtick in the
// command are properly escaped so they don't expand in the outer shell.
func TestExecuteBash_DollarAndBacktick(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	// $VAR should be literal, not expanded by the outer shell
	_, out, err := sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    `echo 'value is $FOO'`,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash returned error: %v", err)
	}
	if out.Stdout != "value is $FOO\n" {
		t.Errorf("stdout = %q, want %q", out.Stdout, "value is $FOO\n")
	}

	// backtick should be literal, not command substitution
	_, out2, err2 := sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    "echo 'tick `tick`'",
	}, pm, cfg)
	if err2 != nil {
		t.Fatalf("sshExecuteBash (backtick) returned error: %v", err2)
	}
	if out2.Stdout != "tick `tick`\n" {
		t.Errorf("stdout = %q, want %q", out2.Stdout, "tick `tick`\n")
	}
}

// TestExecuteBash_Backslash verifies that backslashes in the command are
// preserved correctly.
func TestExecuteBash_Backslash(t *testing.T) {
	_, cfg, pm := setupFullSSHServer(t)
	ctx := context.Background()

	_, out, err := sshExecuteBash(ctx, &mcp.CallToolRequest{}, executeBashInput{
		TargetName: "utest",
		Command:    `echo 'a\nb'`,
	}, pm, cfg)
	if err != nil {
		t.Fatalf("sshExecuteBash returned error: %v", err)
	}
	if out.Stdout != "a\\nb\n" {
		t.Errorf("stdout = %q, want %q", out.Stdout, "a\\nb\n")
	}
}
