package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnitStarted(t *testing.T) {
	list := `[[+]     ] log-notify.user (pid: 2252)
[{+}     ] org.freedesktop.secrets
[{-}]    ] org.freedesktop.nm_dispatcher (exit status: 0)
[{-}]    ] org.example.Broken (exit status: 1)
`
	if !unitStarted(list, "log-notify.user") {
		t.Error("[[+]] must count as started")
	}
	if !unitStarted(list, "org.freedesktop.secrets") {
		t.Error("[{+}] must count as started")
	}
	if unitStarted(list, "org.freedesktop.nm_dispatcher") {
		t.Error("{-} must not count as started")
	}
	if unitStarted(list, "org.example.Missing") {
		t.Error("an absent unit must not count as started")
	}
}

func TestStoppedCleanly(t *testing.T) {
	list := `[{-}]    ] org.freedesktop.nm_dispatcher (exit status: 0)
[{-}]    ] org.example.Broken (exit status: 1)
[[+]]    ] org.example.Running
`
	if !stoppedCleanly(list, "org.freedesktop.nm_dispatcher") {
		t.Error("exit status 0 = the idle-exit clean stop")
	}
	if stoppedCleanly(list, "org.example.Broken") {
		t.Error("exit status 1 = NOT clean")
	}
	if stoppedCleanly(list, "org.example.Running") {
		t.Error("a started unit is not a clean stop")
	}
}

func TestTailDirty(t *testing.T) {
	dir := t.TempDir()
	clean := filepath.Join(dir, "clean.log")
	if err := os.WriteFile(clean, []byte("started\nlistening on the bus\nidle timeout\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if tailDirty(clean) != "" {
		t.Error("a clean log must not be dirty")
	}
	dirty := filepath.Join(dir, "dirty.log")
	if err := os.WriteFile(dirty, []byte("started\npanic: runtime index out of range\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if tailDirty(dirty) == "" {
		t.Error("a panic line = dirty")
	}
	if _, err := os.Stat(filepath.Join(dir, "missing.log")); err == nil {
		t.Fatal("setup")
	}
	if tailDirty(filepath.Join(dir, "missing.log")) != "" {
		t.Error("a missing log = not dirty (the existence check owns that)")
	}
}

func TestTrunc(t *testing.T) {
	if got := trunc("short", 10); got != "short" {
		t.Errorf("trunc = %q", got)
	}
	if got := trunc("0123456789ABCDEF", 10); got != "0123456789…" {
		t.Errorf("trunc = %q", got)
	}
}

func TestJoinWarn(t *testing.T) {
	if got := joinWarn("", "a"); got != "a" {
		t.Errorf("joinWarn = %q", got)
	}
	if got := joinWarn("a", "b"); got != "a; b" {
		t.Errorf("joinWarn = %q", got)
	}
}
