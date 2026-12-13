package service

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSerialLogHasPromptInterleaved — the phase-8 boot of run
// 2026-12-13T03-29-26Z: the serial console interleaved the booster prompt
// MID-WORD with a kernel burst — `Enter pas[ 2.615983] booster: blkinfo
// …sphrase for luks-…` — and the whole-word split-check missed it (no
// injection, 180s booster root timeout, the run died at the SSH gate).
// The tokens must survive an arbitrary split point.
func TestSerialLogHasPromptInterleaved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "serial.log")

	// the REAL interleaving shape from the run (split inside "passphrase")
	intact := "Enter passphrase for luks-32c9b7c9: [ 2.6s] ata4: SATA link down"
	midWord := "Enter pas[    2.615983] booster: blkinfo for /dev/vda1: type=fat\nsphrase for luks-32c9b7c9:found a new device /dev/vda1"
	lateSplit := "Enter passphrase for[    2.6s] booster: blkinfo\nluks-32c9b7c9-ed0e-4784:"

	cases := []struct {
		name  string
		input string
		want  bool
	}{
		{"intact prompt", intact, true},
		{"mid-word split", midWord, true},
		{"late split", lateSplit, true},
		// no prompt: the cmdline + blkinfo lines alone must NOT fire
		{"cmdline+blkinfo only", "rd.luks.name=32c9b7c9 root=UUID=972daebe\nbooster: blkinfo for /dev/vda2: type=luks UUID=32c9b7c9\na mapping for LUKS device /dev/vda2 has been found", false},
		{"empty", "", false},
	}
	for _, tc := range cases {
		if err := os.WriteFile(path, []byte(tc.input), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := serialLogHasPrompt(path, "Enter passphrase for luks-", 0); got != tc.want {
			t.Errorf("%s: serialLogHasPrompt = %v, want %v", tc.name, got, tc.want)
		}
	}
}
