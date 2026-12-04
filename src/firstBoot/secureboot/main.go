package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"feralos/src/utils/shell"
)

func main() {
	shell.SetCaller("secureboot")
	fmt.Println("=== FeralOS — Secure Boot Setup ===")

	// The install config (/opt/feralos/config.yaml) is NOT consumed by this
	// binary: its UEFI keys are generated here from scratch and enrollment
	// is self-contained (a previously loaded cfg was dead weight, removed).

	// --- 1. Install sbctl ---
	fmt.Println("\nInstalling sbctl...")
	// sbsign = the SB signing tool — THIS binary owns it (the tpm binding's
	// UKI rebuild signs through it; the tpm step runs after this one).
	if _, err := shell.ExecuteCmd("", "apk add --no-cache sbctl sbsigntool"); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: failed to install sbctl: %v\n", err)
		os.Exit(1)
	}

	// --- 2. Ensure efivarfs is available ---
	ensureEfivarfs()

	if _, err := os.Stat("/sys/firmware/efi"); os.IsNotExist(err) {
		fmt.Println("WARNING: /sys/firmware/efi not found — skipping Secure Boot enrollment.")
		cleanup()
		return
	}
	if !isMounted("/sys/firmware/efi/efivars") {
		fmt.Println("WARNING: efivarfs not mounted — skipping Secure Boot enrollment.")
		cleanup()
		return
	}

	// --- 3. Check Secure Boot state ---
	fmt.Println("\nCurrent Secure Boot status:")
	_, _ = shell.ExecuteCmd("", "sbctl status")

	// --- 3b. Generate the UEFI keys when missing (the skeaSimpleServer
	// install flow: efi-mkkeys generated them AT INSTALL — never ported to
	// the Go installer, so the enrollment, the UKI-hook signing and the tpm
	// step's sbsign all ran KEYLESS and the SB never enforced).
	if _, err := os.Stat("/etc/uefi-keys/db.key"); os.IsNotExist(err) {
		// efi-mkkeys = its OWN Alpine v3.24 main package (NOT part of
		// efitools — the first attempt failed on that) and generates the
		// full PK/KEK/db set (.crt/.key/.auth/.esl) at /etc/uefi-keys —
		// the skeaSimpleServer-proven paths (secureboot.conf + the tpm
		// step's sbsign read them).
		fmt.Println("Generating the UEFI keys (efi-mkkeys -> /etc/uefi-keys)...")
		if _, err := shell.ExecuteCmd("", "apk add --no-cache efi-mkkeys"); err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: efi-mkkeys install failed: %v\n", err)
			os.Exit(1)
		}
		if _, err := shell.ExecuteCmd("", "efi-mkkeys -s 'FeralOS' -o /etc/uefi-keys"); err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: efi-mkkeys failed: %v\n", err)
			os.Exit(1)
		}
	}
	// --- 3c. UEFI gate: sbctl needs the firmware vars — in QEMU the OVMF
	// vars are fresh/partial ("system is not booted with UEFI") so the
	// enrollment cannot work there. The KEYS are generated anyway (they
	// serve the real hardware: importCerts + the secureboot.conf signing
	// paths + the tpm step's sbsign); the enrollment skips CLEANLY instead
	// of the 3x status/enroll failure noise.
	if _, uefiErr := shell.ExecuteCmd("", "ls /sys/firmware/efi/efivars/ 2>/dev/null | head -n1 | grep -q ."); uefiErr != nil {
		fmt.Println("Not booted with UEFI firmware vars (QEMU) — generating the keys and skipping the enrollment.")
		if err := writeSecurebootConf(); err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: failed to write secureboot.conf: %v\n", err)
			cleanup()
			os.Exit(1)
		}
		cleanup()
		return
	}
	// --- 4. Import certs ---
	importCerts()

	// --- 4b. Provision SetupMode when the firmware never wrote it ---
	// A fresh OVMF_VARS.fd (and some real firmware) ships WITHOUT the
	// SetupMode/SecureBoot variables: sbctl enroll-keys opens
	// efivars/SetupMode-<guid> to check the mode and ABORTS on the missing
	// file — the chicken-and-egg that made every dual-disk enrollment fail.
	// Write SetupMode=1 (attr 0x6 + value 0x01) via efivarfs: a plain
	// non-authenticated variable, accepted on QEMU and real firmware alike.
	// The SB activation itself = the PK write that enroll-keys performs
	// right after.
	// The check = OUTPUT-BASED on purpose: ExecuteCmd SWALLOWS command
	// errors under SKEA_IGNORE_ERRORS=1 (the harness best-effort mode — ADR-016), so an
	// err-based gate never fires. The ls prints the matched filename when
	// the variable exists and NOTHING when it does not.
	lsOut, _ := shell.ExecuteCmd("", "ls /sys/firmware/efi/efivars/SetupMode-* 2>/dev/null")
	if strings.TrimSpace(lsOut) == "" {
		fmt.Println("SetupMode variable missing — provisioning it via efivarfs (attr 0x6, value 1)...")
		if _, err := shell.ExecuteCmd("", "printf '\006\000\000\000\001' > /sys/firmware/efi/efivars/SetupMode-8be4df61-93ca-11d2-aa0d-00e098032b8c"); err != nil {
			fmt.Fprintf(os.Stderr, "ERROR: SetupMode provisioning failed: %v\n", err)
			os.Exit(1)
		}
	}
	// --- 5. Enroll keys ---
	fmt.Println("\nEnrolling keys...")
	_, _ = shell.ExecuteCmd("", "sbctl enroll-keys -m")

	// --- 6. Write secureboot hook config ---
	if err := writeSecurebootConf(); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: failed to write secureboot.conf: %v\n", err)
		cleanup()
		os.Exit(1)
	}

	// --- 7. Verify ---
	fmt.Println("\n=== Verification ===")
	_, _ = shell.ExecuteCmd("", "sbctl status")
	_, _ = shell.ExecuteCmd("", "sbctl verify")

	// --- 7. Cleanup ---
	cleanup()

	fmt.Println("\n=== Setup Complete ===")
	fmt.Println("IMPORTANT: Secure Boot must be enabled in BIOS after enrollment.")
}

func ensureEfivarfs() {
	if isMounted("/sys/firmware/efi/efivars") {
		return
	}
	_, _ = shell.ExecuteCmd("", "modprobe efivarfs")
	_, _ = shell.ExecuteCmd("", "mount -t efivarfs efivarfs /sys/firmware/efi/efivars")
}

func isMounted(path string) bool {
	data, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[1] == path {
			return true
		}
	}
	return false
}

func importCerts() {
	fmt.Println("\nImporting certificates to sbctl...")
	dirs := []string{
		"/var/lib/sbctl",
		"/var/lib/sbctl/keys",
		"/var/lib/sbctl/keys/PK",
		"/var/lib/sbctl/keys/KEK",
		"/var/lib/sbctl/keys/db",
	}
	for _, dir := range dirs {
		_ = os.MkdirAll(dir, 0o755)
	}

	if _, err := os.Stat("/var/lib/sbctl/GUID"); os.IsNotExist(err) {
		uuidBytes, err := os.ReadFile("/proc/sys/kernel/random/uuid")
		if err == nil {
			_ = os.WriteFile("/var/lib/sbctl/GUID", []byte(strings.TrimSpace(string(uuidBytes))), 0o600)
		}
	}

	certs := []struct {
		name string
		crt  string
		key  string
		dir  string
	}{
		{"PK", "PK.crt", "PK.key", "/var/lib/sbctl/keys/PK"},
		{"KEK", "KEK.crt", "KEK.key", "/var/lib/sbctl/keys/KEK"},
		{"db", "db.crt", "db.key", "/var/lib/sbctl/keys/db"},
	}

	for _, cert := range certs {
		srcCrt := filepath.Join("etc", "uefi-keys", cert.crt)
		dstPem := filepath.Join(cert.dir, cert.name+".pem")
		dstKey := filepath.Join(cert.dir, cert.name+".key")

		if _, err := os.Stat(srcCrt); os.IsNotExist(err) {
			continue
		}
		if _, err := os.Stat(dstPem); os.IsNotExist(err) {
			_, _ = shell.ExecuteCmd("", fmt.Sprintf("openssl x509 -in %s -out %s", srcCrt, dstPem))
		}
		srcKey := filepath.Join("etc", "uefi-keys", cert.key)
		if _, err := os.Stat(dstKey); os.IsNotExist(err) {
			_ = copyFile(srcKey, dstKey)
		}
	}
	fmt.Println("Certs imported to /var/lib/sbctl/keys/")
}

func writeSecurebootConf() error {
	fmt.Println("\nWriting secureboot hook config...")
	confContent := `cmdline="$(grep -v '^[[:space:]]*#' /etc/kernel/cmdline | tr '\n' ' ' | sed -e 's/^[[:space:]]*//' -e 's/[[:space:]]*$//')"
: "${cmdline:?refusing: /etc/kernel/cmdline is empty after comment filtering}"
signing_cert="/etc/uefi-keys/db.crt"
signing_key="/etc/uefi-keys/db.key"
output_dir="/boot/efi/Alpine"
output_name="linux-{flavor}.efi"
backup=yes
`
	// Static content via shell.WriteFile (logging rule) instead of the
	// legacy `echo '<escaped>' >` pattern: byte-identical — the echo run
	// trailed echo's newline after the already-newline-terminated content.
	// Parent dir (/etc/kernel-hooks.d) is created 0755 by WriteFile's
	// MkdirAll (the separate mkdir call is subsumed). The error is fatal:
	// without this file the kernel hook never re-signs/re-binds the UKI
	// after updates — failing loudly here beats a silently broken boot.
	// NOTE (efi-mkuki -c unification round): the cmdline here keeps its
	// runtime `$(grep ...)` substitution — efi-mkuki SOURCES this conf
	// at hook time, so the value is evaluated by the hook itself, not
	// embedded by our Go code — no embedding-form change applies.
	// NOTE (comment-filter alignment round): the filter mirrors tpm's
	// filterCmdlineComments (same shape as the boot.go hook / uki.go):
	// comments at any indent dropped, lines joined to one space-separated
	// line, edges trimmed. Empty case (comment-only file): the inline
	// SELF-GUARD right after the assignment (POSIX `:?` expansion) aborts
	// the shell with a clear message whether this conf is sourced or
	// executed — the kernel hook fails loudly, the existing UKI stays and
	// the system still boots. The empty-cmdline refusals in the Go
	// consumers (uki.go guard, tpm rebuildSignedUKI branch) remain for
	// their own flows.
	if err := shell.WriteFile("", "/etc/kernel-hooks.d/secureboot.conf", []byte(confContent+"\n"), 0644); err != nil {
		return fmt.Errorf("failed to write secureboot.conf: %w", err)
	}
	return nil
}

func cleanup() {
	fmt.Println("\nCleaning up...")
	// sbctl was installed temporarily for enroll-keys (keys live in
	// /var/lib/sbctl + UEFI db). efi-mkkeys is not used by this flow —
	// enrollment goes through sbctl, UKI building through efi-mkuki.
	_, _ = shell.ExecuteCmd("", "apk del sbctl")
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o600)
}
