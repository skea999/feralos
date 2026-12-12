package main

import (
	"os"
	"path/filepath"
	"strings"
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

func TestLoadExemptionsEmbedded(t *testing.T) {
	names, err := loadExemptions("")
	if err != nil {
		t.Fatalf("the embedded exemptions must parse: %v", err)
	}
	reason, ok := names["org.bluez.mesh"]
	if !ok {
		t.Fatal("org.bluez.mesh must be exempt (the adapterless QEMU gap)")
	}
	if !strings.Contains(reason, "Bluetooth adapter") {
		t.Errorf("exemption reason = %q", reason)
	}
}

func TestLoadExemptionsOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ex.yaml")
	if err := os.WriteFile(path, []byte("exemptions:\n  - name: org.example.Gone\n    reason: upstream broken\n    date: 2026-12-12\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	names, err := loadExemptions(path)
	if err != nil {
		t.Fatalf("override: %v", err)
	}
	if reason, ok := names["org.example.Gone"]; !ok || reason != "upstream broken" {
		t.Errorf("override exemption = %q, %v", reason, ok)
	}
	if _, ok := names["org.bluez.mesh"]; ok {
		t.Error("an override file REPLACES the embedded set")
	}
}

func TestFirstLine(t *testing.T) {
	if got := firstLine("one\ntwo\nthree"); got != "one" {
		t.Errorf("firstLine = %q", got)
	}
	if got := firstLine("no-newline"); got != "no-newline" {
		t.Errorf("firstLine = %q", got)
	}
}
