//go:build unit

package main

import (
	"strings"
	"testing"
)

// setupEnv sets environment variables for the test and registers cleanup.
func setupEnv(t *testing.T, vars map[string]string) {
	t.Helper()
	for k, v := range vars {
		t.Setenv(k, v)
	}
}

// clearEnv unsets environment variables for the test.
func clearEnv(t *testing.T, keys ...string) {
	t.Helper()
	for _, k := range keys {
		os := k
		t.Setenv(os, "")
	}
}

func TestParseHostString(t *testing.T) {
	tests := []struct {
		name         string
		input        string
		wantUser     string
		wantPassword string
		wantHost     string
		wantPort     int
		wantErr      string // substring to check in error; empty means no error expected
	}{
		{
			name:         "valid full format with port",
			input:        "root:secret@192.168.1.100:2222",
			wantUser:     "root",
			wantPassword: "secret",
			wantHost:     "192.168.1.100",
			wantPort:     2222,
		},
		{
			name:         "default port when no port specified",
			input:        "user:pass@myhost.example.com",
			wantUser:     "user",
			wantPassword: "pass",
			wantHost:     "myhost.example.com",
			wantPort:     22,
		},
		{
			name:         "URL-encoded password with at sign and colon",
			input:        "user:p%40ss%3Aword@host:22",
			wantUser:     "user",
			wantPassword: "p@ss:word",
			wantHost:     "host",
			wantPort:     22,
		},
		{
			name:         "password with literal colon (split on first colon)",
			input:        "user:pa:ss@host",
			wantUser:     "user",
			wantPassword: "pa:ss",
			wantHost:     "host",
			wantPort:     22,
		},
		{
			name:         "URL-encoded at sign in password only",
			input:        "user:p%40ss@host",
			wantUser:     "user",
			wantPassword: "p@ss",
			wantHost:     "host",
			wantPort:     22,
		},
		{
			name:    "missing at separator",
			input:   "noolat",
			wantErr: "missing '@' separator",
		},
		{
			name:    "empty string",
			input:   "",
			wantErr: "credential string is empty",
		},
		{
			name:    "invalid port number",
			input:   "user:pass@host:abc",
			wantErr: "invalid port number",
		},
		{
			name:    "port out of range (zero)",
			input:   "user:pass@host:0",
			wantErr: "port number 0 out of range",
		},
		{
			name:    "missing colon in credentials",
			input:   "userpass@host",
			wantErr: "missing ':' separator",
		},
		{
			name:    "empty username",
			input:   ":pass@host",
			wantErr: "username is empty",
		},
		{
			name:    "empty hostname",
			input:   "user:pass@:22",
			wantErr: "hostname is empty",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			user, password, host, port, err := parseHostString(tt.input)

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tt.wantErr)
				}
				if !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tt.wantErr, err.Error())
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if user != tt.wantUser {
				t.Errorf("user = %q, want %q", user, tt.wantUser)
			}
			if password != tt.wantPassword {
				t.Errorf("password = %q, want %q", password, tt.wantPassword)
			}
			if host != tt.wantHost {
				t.Errorf("host = %q, want %q", host, tt.wantHost)
			}
			if port != tt.wantPort {
				t.Errorf("port = %d, want %d", port, tt.wantPort)
			}
		})
	}
}

func TestLoadConfig_ValidMultipleTargets(t *testing.T) {
	setupEnv(t, map[string]string{
		"SSH_TARGETS":  `{"vm1":"Primary dev VM","vm2":"Production DB"}`,
		"SSH_VM1_HOST": "root:pass123@192.168.1.100:22",
		"SSH_VM2_HOST": "deployer:secret@prod.example.com:2222",
	})

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() unexpected error: %v", err)
	}

	if len(cfg.Targets) != 2 {
		t.Fatalf("expected 2 targets, got %d", len(cfg.Targets))
	}

	vm1, ok := cfg.Targets["vm1"]
	if !ok {
		t.Fatal("target vm1 not found")
	}
	if vm1.User != "root" {
		t.Errorf("vm1.User = %q, want %q", vm1.User, "root")
	}
	if vm1.Password != "pass123" {
		t.Errorf("vm1.Password = %q, want %q", vm1.Password, "pass123")
	}
	if vm1.Host != "192.168.1.100" {
		t.Errorf("vm1.Host = %q, want %q", vm1.Host, "192.168.1.100")
	}
	if vm1.Port != 22 {
		t.Errorf("vm1.Port = %d, want 22", vm1.Port)
	}
	if vm1.Description != "Primary dev VM" {
		t.Errorf("vm1.Description = %q, want %q", vm1.Description, "Primary dev VM")
	}

	vm2, ok := cfg.Targets["vm2"]
	if !ok {
		t.Fatal("target vm2 not found")
	}
	if vm2.User != "deployer" {
		t.Errorf("vm2.User = %q, want %q", vm2.User, "deployer")
	}
	if vm2.Host != "prod.example.com" {
		t.Errorf("vm2.Host = %q, want %q", vm2.Host, "prod.example.com")
	}
	if vm2.Port != 2222 {
		t.Errorf("vm2.Port = %d, want 2222", vm2.Port)
	}
}

func TestLoadConfig_MissingSSHTargets(t *testing.T) {
	clearEnv(t, "SSH_TARGETS")

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("expected error for missing SSH_TARGETS, got nil")
	}
	if !strings.Contains(err.Error(), "SSH_TARGETS") {
		t.Errorf("error should mention SSH_TARGETS, got: %v", err)
	}
}

func TestLoadConfig_InvalidJSON(t *testing.T) {
	setupEnv(t, map[string]string{
		"SSH_TARGETS": `{invalid`,
	})

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("expected error for invalid JSON, got nil")
	}
	if !strings.Contains(err.Error(), "JSON") {
		t.Errorf("error should mention JSON, got: %v", err)
	}
}

func TestLoadConfig_EmptyTargetsJSON(t *testing.T) {
	setupEnv(t, map[string]string{
		"SSH_TARGETS": `{}`,
	})

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("expected error for empty targets JSON, got nil")
	}
	if !strings.Contains(err.Error(), "no targets") {
		t.Errorf("error should mention 'no targets', got: %v", err)
	}
}

func TestLoadConfig_MissingPerTargetHost(t *testing.T) {
	setupEnv(t, map[string]string{
		"SSH_TARGETS": `{"vm1":"Test VM"}`,
	})
	clearEnv(t, "SSH_VM1_HOST")

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("expected error for missing SSH_VM1_HOST, got nil")
	}
	if !strings.Contains(err.Error(), "SSH_VM1_HOST") {
		t.Errorf("error should mention SSH_VM1_HOST, got: %v", err)
	}
}

func TestGetTarget_ValidName(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{
			"vm1": {
				Name:        "vm1",
				Description: "Primary dev VM",
				User:        "root",
				Password:    "pass123",
				Host:        "192.168.1.100",
				Port:        22,
			},
		},
	}

	target, err := cfg.GetTarget("vm1")
	if err != nil {
		t.Fatalf("GetTarget(vm1) unexpected error: %v", err)
	}
	if target.Name != "vm1" {
		t.Errorf("Name = %q, want %q", target.Name, "vm1")
	}
	if target.User != "root" {
		t.Errorf("User = %q, want %q", target.User, "root")
	}
	if target.Host != "192.168.1.100" {
		t.Errorf("Host = %q, want %q", target.Host, "192.168.1.100")
	}
	if target.Port != 22 {
		t.Errorf("Port = %d, want 22", target.Port)
	}
}

func TestGetTarget_UnknownName(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{},
	}

	_, err := cfg.GetTarget("nonexistent")
	if err == nil {
		t.Fatal("expected error for unknown target, got nil")
	}
	if !strings.Contains(err.Error(), "unknown target") {
		t.Errorf("error should contain 'unknown target', got: %v", err)
	}
}

func TestTargetNames_Sorted(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{
			"vm2": {},
			"vm1": {},
			"a":   {},
		},
	}

	names := cfg.TargetNames()
	if len(names) != 3 {
		t.Fatalf("expected 3 names, got %d", len(names))
	}
	expected := []string{"a", "vm1", "vm2"}
	for i, want := range expected {
		if names[i] != want {
			t.Errorf("names[%d] = %q, want %q", i, names[i], want)
		}
	}
}

func TestTargetNames_Empty(t *testing.T) {
	cfg := &Config{
		Targets: map[string]*SSHTargetConfig{},
	}

	names := cfg.TargetNames()
	if len(names) != 0 {
		t.Errorf("expected empty slice, got %v", names)
	}
}
