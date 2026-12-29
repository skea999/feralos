package installer

// Shared helpers for the ported installer tests (owner rule 2026-12-29: the
// installer source carries no unit tests — every installer test lives in the
// harness and imports the installer module test-only).

import (
	"os"
	"path/filepath"
	"testing"
)

// shortPassword = shared goconst literal across the ported config tests.
const shortPassword = "abc"

// chdirSrc moves the test CWD to <repo>/src (LoadConfig resolves
// internal_rules relative to it) and restores it on cleanup. The harness
// tests run from tests/harness/internal/installer, so src is four levels up.
func chdirSrc(t *testing.T) {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(filepath.Join("..", "..", "..", "..", "src")); err != nil {
		t.Fatalf("chdir src: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
}

// restoreEnv registers cleanup restoring an env var to its prior state
// (LoadConfig sets SKEA_IGNORE_ERRORS=1 for ignoreErrors fixtures).
func restoreEnv(t *testing.T, key string) {
	t.Helper()
	if prior, ok := os.LookupEnv(key); ok {
		t.Cleanup(func() { _ = os.Setenv(key, prior) })
		return
	}
	t.Cleanup(func() { _ = os.Unsetenv(key) })
}
