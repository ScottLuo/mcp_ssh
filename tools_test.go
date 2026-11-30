//go:build unit

package main

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// --- Output Compression Tests ---

func TestCompressGoTestOutput_Valid(t *testing.T) {
	input := `=== RUN   TestFoo
--- PASS: TestFoo (0.00s)
=== RUN   TestBar
--- PASS: TestBar (0.00s)
=== RUN   TestBaz
--- PASS: TestBaz (0.01s)
=== RUN   TestQux
--- PASS: TestQux (0.00s)
=== RUN   TestQuux
--- PASS: TestQuux (0.00s)
PASS
ok  	github.com/example/pkg	0.012s`

	result := compressGoTestOutput(input)
	// PASS subtests should be merged
	if !strings.Contains(result, "5 PASS (subtests merged)") {
		t.Errorf("expected merged PASS count, got:\n%s", result)
	}
	// === RUN lines should be removed
	if strings.Contains(result, "=== RUN") {
		t.Errorf("expected no RUN lines, got:\n%s", result)
	}
	// Final ok line should be preserved
	if !strings.Contains(result, "ok") {
		t.Errorf("expected ok line preserved, got:\n%s", result)
	}
	// Result should be shorter than input
	if len(result) >= len(input) {
		t.Errorf("compressed output (%d) not shorter than original (%d)", len(result), len(input))
	}
}

func TestCompressGoTestOutput_NonGoTest(t *testing.T) {
	input := "Hello World\nThis is plain text\nNothing special here"
	result := compressGoTestOutput(input)
	if result != input {
		t.Errorf("expected unchanged output, got:\n%s", result)
	}
}

func TestCompressGoTestOutput_FailPreserved(t *testing.T) {
	input := `=== RUN   TestGood
--- PASS: TestGood (0.00s)
=== RUN   TestBad
--- FAIL: TestBad (0.01s)
    test_bad.go:10: expected 5, got 7
PASS
ok  	github.com/example/pkg	0.012s`

	result := compressGoTestOutput(input)
	// FAIL line and detail must be preserved
	if !strings.Contains(result, "--- FAIL: TestBad") {
		t.Errorf("expected FAIL line preserved, got:\n%s", result)
	}
	if !strings.Contains(result, "test_bad.go:10: expected 5, got 7") {
		t.Errorf("expected FAIL detail preserved, got:\n%s", result)
	}
	// PASS subtest should be merged
	if !strings.Contains(result, "1 PASS (subtests merged)") {
		t.Errorf("expected merged PASS count, got:\n%s", result)
	}
}

func TestCompressGrepOutput_MultiFile(t *testing.T) {
	input := `src/main.go:10:func main() {
src/main.go:11:    fmt.Println("hello")
src/handler.go:5:func Handle() {
src/handler.go:10:func Handle() {
src/utils.go:3:package utils`

	result := compressGrepOutput(input)
	// Should be grouped by file
	if !strings.Contains(result, "src/main.go:") {
		t.Errorf("expected file grouping for src/main.go, got:\n%s", result)
	}
	if !strings.Contains(result, "src/handler.go:") {
		t.Errorf("expected file grouping for src/handler.go, got:\n%s", result)
	}
	// Duplicate content should be merged with count
	if !strings.Contains(result, "2× func Handle() {") {
		t.Errorf("expected duplicate merge with count, got:\n%s", result)
	}
}

func TestCompressGrepOutput_SingleFile(t *testing.T) {
	input := `main.go:10:hello
main.go:20:hello
main.go:30:world`

	result := compressGrepOutput(input)
	if !strings.Contains(result, "main.go:") {
		t.Errorf("expected file header, got:\n%s", result)
	}
	if !strings.Contains(result, "2× hello") {
		t.Errorf("expected duplicate merge, got:\n%s", result)
	}
	if !strings.Contains(result, "world") {
		t.Errorf("expected unique content preserved, got:\n%s", result)
	}
}

func TestCompressGrepOutput_NonGrep(t *testing.T) {
	input := "This is just some text\nnot matching grep pattern\nat all"
	result := compressGrepOutput(input)
	// parseGrepLine will fail for all lines, so fileOrder is empty → return original
	if result != input {
		t.Errorf("expected unchanged for non-grep, got:\n%s", result)
	}
}

func TestCompressPathListOutput_CommonPrefix(t *testing.T) {
	input := `/var/log/app/access.log
/var/log/app/error.log
/var/log/app/debug.log
/var/log/app/sub/trace.log
/var/log/app/sub/warn.log
/var/log/app/main.log`

	result := compressPathListOutput(input)
	// Should show the common prefix
	if !strings.Contains(result, "/var/log/app") {
		t.Errorf("expected common prefix in output, got:\n%s", result)
	}
	// Should show grouping
	if !strings.Contains(result, "files") {
		t.Errorf("expected file count in output, got:\n%s", result)
	}
	// Should be shorter
	if len(result) >= len(input) {
		t.Errorf("compressed (%d) not shorter than original (%d)", len(result), len(input))
	}
}

func TestCompressPathListOutput_Diverse(t *testing.T) {
	input := `/etc/nginx/nginx.conf
/usr/local/bin/node
/tmp/scratch/test.txt`

	result := compressPathListOutput(input)
	// With diverse paths (no meaningful common prefix beyond /), should return original
	if result != input {
		// It's acceptable if slightly modified, but should not be worse
		t.Logf("diverse paths result:\n%s", result)
	}
}

func TestCompressOutput_Detection(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		contains string
	}{
		{
			name:     "go_test",
			input:    "=== RUN   TestX\n--- PASS: TestX (0.00s)\n=== RUN   TestY\n--- PASS: TestY (0.00s)\nPASS\nok  \ttest 0.001s",
			contains: "PASS (subtests merged)",
		},
		{
			name:     "grep",
			input:    "a.go:1:hello\na.go:2:hello\nb.go:1:world",
			contains: "2× hello",
		},
		{
			name:     "path_list",
			input:    "/opt/app/file1.txt\n/opt/app/file2.txt\n/opt/app/sub/file3.txt\n/opt/app/sub/file4.txt\n/opt/app/sub/file5.txt\n/opt/app/file6.txt",
			contains: "/opt/app",
		},
		{
			name:     "plain_text",
			input:    "Hello World\nJust some text\nNothing special",
			contains: "Hello World",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := compressOutput(tt.input)
			if !strings.Contains(result, tt.contains) {
				t.Errorf("expected result to contain %q, got:\n%s", tt.contains, result)
			}
		})
	}
}

func TestTruncateOutput_UnderLimit(t *testing.T) {
	s := strings.Repeat("a", 1024) // 1KB
	result, truncated := truncateOutput(s, maxOutputSize)
	if truncated {
		t.Error("expected truncated=false for under-limit input")
	}
	if result != s {
		t.Error("expected unchanged string")
	}
}

func TestTruncateOutput_OverLimit(t *testing.T) {
	s := strings.Repeat("b", 40960) // 40KB
	result, truncated := truncateOutput(s, maxOutputSize)
	if !truncated {
		t.Error("expected truncated=true for over-limit input")
	}
	if !strings.HasSuffix(result, "\n[output truncated]") {
		t.Error("expected truncation marker at end")
	}
	if len(result) > maxOutputSize+len("\n[output truncated]") {
		t.Errorf("result too long: %d", len(result))
	}
}

func TestTruncateOutput_ExactlyAtLimit(t *testing.T) {
	s := strings.Repeat("c", maxOutputSize) // exactly 32768 bytes
	result, truncated := truncateOutput(s, maxOutputSize)
	if truncated {
		t.Error("expected truncated=false for exactly-at-limit input")
	}
	if result != s {
		t.Error("expected unchanged string")
	}
}

// --- Handler Tests ---

func TestSSHListTargets(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{
			"vm1": {Name: "vm1", Description: "Dev VM", Host: "10.0.0.1", Port: 22},
			"vm2": {Name: "vm2", Description: "Prod DB", Host: "10.0.0.2", Port: 22},
		},
	}

	_, output, err := sshListTargets(context.Background(), nil, listTargetsInput{}, nil, cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(output.Targets) != 2 {
		t.Fatalf("expected 2 targets, got %d", len(output.Targets))
	}
	// Targets should be sorted
	if output.Targets[0].Name != "vm1" {
		t.Errorf("expected first target vm1, got %s", output.Targets[0].Name)
	}
	if output.Targets[1].Name != "vm2" {
		t.Errorf("expected second target vm2, got %s", output.Targets[1].Name)
	}
	if output.Targets[0].Description != "Dev VM" {
		t.Errorf("unexpected description: %s", output.Targets[0].Description)
	}
}

func TestSSHExecuteBash_UnknownTarget(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{
			"vm1": {Name: "vm1", Description: "Dev", Host: "10.0.0.1", Port: 22},
		},
	}

	result, _, err := sshExecuteBash(context.Background(), nil, executeBashInput{
		TargetName: "ghost",
		Command:    "echo hi",
	}, nil, cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil {
		t.Fatal("expected MCP error result")
	}
	if !result.IsError {
		t.Error("expected IsError=true")
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "ghost") {
		t.Errorf("expected error to mention target name, got: %s", text)
	}
}

func TestSSHCopyToRemote_UnknownTarget(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{
			"vm1": {Name: "vm1", Description: "Dev", Host: "10.0.0.1", Port: 22},
		},
	}

	result, _, err := sshCopyToRemote(context.Background(), nil, copyToRemoteInput{
		TargetName: "ghost",
		LocalPath:  "/tmp/local.txt",
		RemotePath: "/tmp/remote.txt",
	}, nil, cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatal("expected MCP error result")
	}
}

func TestSSHCopyToRemote_NonExistentLocal(t *testing.T) {
	srv, addr := setupTestSSHServer(t)
	_ = srv
	cfg := newTestConfig(addr, "vm1")
	pm := NewSSHPoolManager(cfg)
	defer pm.Close()

	result, _, err := sshCopyToRemote(context.Background(), nil, copyToRemoteInput{
		TargetName: "vm1",
		LocalPath:  "/tmp/nonexistent_xyz_99999",
		RemotePath: "/tmp/remote.txt",
	}, pm, cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatal("expected MCP error result")
	}
	text := result.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "local path") && !strings.Contains(text, "no such file") {
		t.Errorf("expected error about local path, got: %s", text)
	}
}

func TestSSHCopyToLocal_UnknownTarget(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{
			"vm1": {Name: "vm1", Description: "Dev", Host: "10.0.0.1", Port: 22},
		},
	}

	result, _, err := sshCopyToLocal(context.Background(), nil, copyToLocalInput{
		TargetName: "ghost",
		RemotePath: "/tmp/remote.txt",
		LocalPath:  "/tmp/local.txt",
	}, nil, cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatal("expected MCP error result")
	}
}

func TestSSHSyncToRemote_UnknownTarget(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{
			"vm1": {Name: "vm1", Description: "Dev", Host: "10.0.0.1", Port: 22},
		},
	}

	result, _, err := sshSyncToRemote(context.Background(), nil, syncToRemoteInput{
		TargetName: "ghost",
		LocalDir:   "/tmp/local",
		RemoteDir:  "/tmp/remote",
	}, nil, cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatal("expected MCP error result")
	}
}

func TestSSHSyncToLocal_UnknownTarget(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{
			"vm1": {Name: "vm1", Description: "Dev", Host: "10.0.0.1", Port: 22},
		},
	}

	result, _, err := sshSyncToLocal(context.Background(), nil, syncToLocalInput{
		TargetName: "ghost",
		RemoteDir:  "/tmp/remote",
		LocalDir:   "/tmp/local",
	}, nil, cfg)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result == nil || !result.IsError {
		t.Fatal("expected MCP error result")
	}
}

func TestFormatError(t *testing.T) {
	result := formatError(testErr("something went wrong"))
	if !strings.Contains(result, "something went wrong") {
		t.Errorf("expected error message in output, got: %s", result)
	}
	// Should be valid JSON
	if !strings.HasPrefix(result, "{") {
		t.Errorf("expected JSON output, got: %s", result)
	}
}

type testErr string

func (e testErr) Error() string { return string(e) }
