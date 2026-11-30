//go:build unit

package main

import (
	"encoding/json"
	"testing"
)

// TestInputJSONDecoding verifies that each tool input struct decodes from the
// exact JSON shape produced by the MCP protocol. This locks in the json tag
// contract that tools.go will later rely on when the SDK unmarshals request
// arguments into these structs.
func TestInputJSONDecoding(t *testing.T) {
	tests := []struct {
		name string
		// raw is the JSON payload to decode.
		raw string
		// check asserts the decoded struct's fields.
		check func(t *testing.T)
	}{
		{
			name: "executeBash",
			raw:  `{"target_name":"vm1","command":"echo hello"}`,
			check: func(t *testing.T) {
				var in executeBashInput
				if err := json.Unmarshal([]byte(`{"target_name":"vm1","command":"echo hello"}`), &in); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if in.TargetName != "vm1" {
					t.Errorf("TargetName = %q, want %q", in.TargetName, "vm1")
				}
				if in.Command != "echo hello" {
					t.Errorf("Command = %q, want %q", in.Command, "echo hello")
				}
			},
		},
		{
			name: "copyToRemote",
			raw:  `{"target_name":"vm1","local_path":"/tmp/a","remote_path":"/remote/a"}`,
			check: func(t *testing.T) {
				var in copyToRemoteInput
				if err := json.Unmarshal([]byte(`{"target_name":"vm1","local_path":"/tmp/a","remote_path":"/remote/a"}`), &in); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if in.TargetName != "vm1" {
					t.Errorf("TargetName = %q, want %q", in.TargetName, "vm1")
				}
				if in.LocalPath != "/tmp/a" {
					t.Errorf("LocalPath = %q, want %q", in.LocalPath, "/tmp/a")
				}
				if in.RemotePath != "/remote/a" {
					t.Errorf("RemotePath = %q, want %q", in.RemotePath, "/remote/a")
				}
			},
		},
		{
			name: "copyToLocal",
			raw:  `{"target_name":"vm1","remote_path":"/remote/b","local_path":"/tmp/b"}`,
			check: func(t *testing.T) {
				var in copyToLocalInput
				if err := json.Unmarshal([]byte(`{"target_name":"vm1","remote_path":"/remote/b","local_path":"/tmp/b"}`), &in); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if in.TargetName != "vm1" {
					t.Errorf("TargetName = %q, want %q", in.TargetName, "vm1")
				}
				if in.RemotePath != "/remote/b" {
					t.Errorf("RemotePath = %q, want %q", in.RemotePath, "/remote/b")
				}
				if in.LocalPath != "/tmp/b" {
					t.Errorf("LocalPath = %q, want %q", in.LocalPath, "/tmp/b")
				}
			},
		},
		{
			name: "syncToRemote",
			raw:  `{"target_name":"vm1","local_dir":"/tmp/d","remote_dir":"/remote/d"}`,
			check: func(t *testing.T) {
				var in syncToRemoteInput
				if err := json.Unmarshal([]byte(`{"target_name":"vm1","local_dir":"/tmp/d","remote_dir":"/remote/d"}`), &in); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if in.TargetName != "vm1" {
					t.Errorf("TargetName = %q, want %q", in.TargetName, "vm1")
				}
				if in.LocalDir != "/tmp/d" {
					t.Errorf("LocalDir = %q, want %q", in.LocalDir, "/tmp/d")
				}
				if in.RemoteDir != "/remote/d" {
					t.Errorf("RemoteDir = %q, want %q", in.RemoteDir, "/remote/d")
				}
			},
		},
		{
			name: "syncToLocal",
			raw:  `{"target_name":"vm1","remote_dir":"/remote/e","local_dir":"/tmp/e"}`,
			check: func(t *testing.T) {
				var in syncToLocalInput
				if err := json.Unmarshal([]byte(`{"target_name":"vm1","remote_dir":"/remote/e","local_dir":"/tmp/e"}`), &in); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				if in.TargetName != "vm1" {
					t.Errorf("TargetName = %q, want %q", in.TargetName, "vm1")
				}
				if in.RemoteDir != "/remote/e" {
					t.Errorf("RemoteDir = %q, want %q", in.RemoteDir, "/remote/e")
				}
				if in.LocalDir != "/tmp/e" {
					t.Errorf("LocalDir = %q, want %q", in.LocalDir, "/tmp/e")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Decoding the same payload into the struct proves the
			// json tags map snake_case keys to the Go fields.
			_ = tt.raw // raw kept for readability / future assertion use
			tt.check(t)
		})
	}
}

// TestOutputJSONEncoding verifies that each tool output struct encodes to the
// exact JSON shape the MCP client expects. This locks in the json tag
// contract that the tool handlers will rely on when building responses.
func TestOutputJSONEncoding(t *testing.T) {
	tests := []struct {
		name    string
		payload string // expected JSON object
		encode  func() []byte
	}{
		{
			name: "listTargetsOutput",
			encode: func() []byte {
				out := listTargetsOutput{
					Targets: []TargetInfo{
						{Name: "vm1", Description: "Primary dev VM"},
						{Name: "vm2", Description: "Prod DB"},
					},
				}
				b, _ := json.Marshal(out)
				return b
			},
			payload: `{"targets":[{"name":"vm1","description":"Primary dev VM"},{"name":"vm2","description":"Prod DB"}]}`,
		},
		{
			name: "executeBashOutput",
			encode: func() []byte {
				out := executeBashOutput{
					Stdout:     "hello\n",
					Stderr:     "",
					ReturnCode: 0,
					TimedOut:   false,
					Truncated:  true,
					Duration:   12345,
				}
				b, _ := json.Marshal(out)
				return b
			},
			payload: `{"stdout":"hello\n","stderr":"","return_code":0,"timed_out":false,"truncated":true,"duration":12345}`,
		},
		{
			name: "copyResultOutput",
			encode: func() []byte {
				out := copyResultOutput{Success: true, FilesCopied: 2, BytesCopied: 4096}
				b, _ := json.Marshal(out)
				return b
			},
			payload: `{"success":true,"files_copied":2,"bytes_copied":4096}`,
		},
		{
			name: "syncResultOutput",
			encode: func() []byte {
				out := syncResultOutput{Success: true, FilesSynced: 1, FilesUnchanged: 3}
				b, _ := json.Marshal(out)
				return b
			},
			payload: `{"success":true,"files_synced":1,"files_unchanged":3}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.encode()
			if string(got) != tt.payload {
				t.Errorf("json mismatch:\n got: %s\nwant: %s", got, tt.payload)
			}
		})
	}
}

// TestTargetInfoJSON verifies TargetInfo round-trips through JSON with the
// documented snake_case keys.
func TestTargetInfoJSON(t *testing.T) {
	in := `{"name":"vm1","description":"desc"}`
	var ti TargetInfo
	if err := json.Unmarshal([]byte(in), &ti); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if ti.Name != "vm1" || ti.Description != "desc" {
		t.Errorf("got %+v, want Name=vm1 Description=desc", ti)
	}
	b, err := json.Marshal(ti)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(b) != in {
		t.Errorf("round-trip mismatch: got %s, want %s", b, in)
	}
}

// TestConfigStructure verifies the Config and SSHTargetConfig shapes,
// including that a target is reachable through the Targets map by name.
func TestConfigStructure(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{
			"vm1": {
				Name:        "vm1",
				Description: "Primary dev VM",
				User:        "root",
				Password:    "secret",
				Host:        "192.168.1.100",
				Port:        2222,
			},
		},
	}

	got, ok := cfg.Targets["vm1"]
	if !ok {
		t.Fatal("vm1 missing from Targets map")
	}
	if got.User != "root" || got.Password != "secret" || got.Host != "192.168.1.100" || got.Port != 2222 {
		t.Errorf("unexpected target fields: %+v", got)
	}
	if len(cfg.Targets) != 1 {
		t.Errorf("expected 1 target, got %d", len(cfg.Targets))
	}
}
