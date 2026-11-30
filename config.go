package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
)

// LoadConfig reads configuration from environment variables.
//
// SSH_TARGETS: JSON object mapping target names to descriptions.
// Example: {"vm1":"Primary dev VM","vm2":"Production DB"}
//
// SSH_<TARGET>_HOST: Credential string for each target (uppercase target name).
// Format: username:password@hostname:port (port optional, defaults to 22)
// Example: SSH_VM1_HOST=root:pass123@192.168.1.100:22
func LoadConfig() (*Config, error) {
	raw := os.Getenv("SSH_TARGETS")
	if raw == "" {
		return nil, fmt.Errorf("environment variable SSH_TARGETS is not set or empty")
	}

	var targets map[string]string
	if err := json.Unmarshal([]byte(raw), &targets); err != nil {
		return nil, fmt.Errorf("failed to parse SSH_TARGETS as JSON: %w", err)
	}

	if len(targets) == 0 {
		return nil, fmt.Errorf("SSH_TARGETS contains no targets")
	}

	cfg := &Config{
		Targets: make(map[string]*SSHTargetConfig, len(targets)),
	}

	for name, desc := range targets {
		envKey := "SSH_" + strings.ToUpper(name) + "_HOST"
		val := os.Getenv(envKey)
		if val == "" {
			return nil, fmt.Errorf("environment variable %s is not set or empty (required for target %q)", envKey, name)
		}

		user, password, host, port, err := parseHostString(val)
		if err != nil {
			return nil, fmt.Errorf("target %q: %w", name, err)
		}

		cfg.Targets[name] = &SSHTargetConfig{
			Name:        name,
			Description: desc,
			User:        user,
			Password:    password,
			Host:        host,
			Port:        port,
		}
	}

	return cfg, nil
}

// parseHostString parses a credential string of format "user:password@host:port".
//
// Rules:
//   - Split on the LAST '@' to separate credentials from host portion.
//   - Left of '@': split on FIRST ':' to get user and password.
//   - Apply url.QueryUnescape() to the password portion.
//   - Right of '@': split on LAST ':' to get host and optional port.
//   - If no port, default to 22.
//
// Error cases: empty string, missing '@', no ':' in credentials part,
// invalid port number, empty username, empty hostname.
func parseHostString(raw string) (user, password, host string, port int, err error) {
	if raw == "" {
		return "", "", "", 0, fmt.Errorf("credential string is empty")
	}

	atIdx := strings.LastIndex(raw, "@")
	if atIdx < 0 {
		return "", "", "", 0, fmt.Errorf("credential string missing '@' separator: %q", raw)
	}

	credPart := raw[:atIdx]
	hostPart := raw[atIdx+1:]

	colonIdx := strings.Index(credPart, ":")
	if colonIdx < 0 {
		return "", "", "", 0, fmt.Errorf("credential string missing ':' separator between user and password")
	}

	user = credPart[:colonIdx]
	passwordRaw := credPart[colonIdx+1:]

	if user == "" {
		return "", "", "", 0, fmt.Errorf("username is empty")
	}

	decoded, err := url.QueryUnescape(passwordRaw)
	if err != nil {
		return "", "", "", 0, fmt.Errorf("failed to URL-decode password: %w", err)
	}
	password = decoded

	// Split host part on LAST ':' to handle host and optional port.
	lastColon := strings.LastIndex(hostPart, ":")
	if lastColon < 0 {
		host = hostPart
		port = 22
	} else {
		host = hostPart[:lastColon]
		portStr := hostPart[lastColon+1:]
		p, err := strconv.Atoi(portStr)
		if err != nil {
			return "", "", "", 0, fmt.Errorf("invalid port number %q: %w", portStr, err)
		}
		if p <= 0 || p > 65535 {
			return "", "", "", 0, fmt.Errorf("port number %d out of range", p)
		}
		port = p
	}

	if host == "" {
		return "", "", "", 0, fmt.Errorf("hostname is empty")
	}

	return user, password, host, port, nil
}

// GetTarget returns the SSHTargetConfig for the given name.
func (c *Config) GetTarget(name string) (*SSHTargetConfig, error) {
	t, ok := c.Targets[name]
	if !ok {
		return nil, fmt.Errorf("unknown target %q", name)
	}
	return t, nil
}

// TargetNames returns a sorted (lexicographic) slice of all target names.
func (c *Config) TargetNames() []string {
	names := make([]string, 0, len(c.Targets))
	for name := range c.Targets {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
