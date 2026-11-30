//go:build unit

package main

import "testing"

// TestVersion_Default verifies that the build version defaults to "dev"
// before any ldflags injection. This matches the convention used by the
// mcp_postgresql reference project.
func TestVersion_Default(t *testing.T) {
	if version != "dev" {
		t.Errorf("expected default version to be %q, got %q", "dev", version)
	}
}
