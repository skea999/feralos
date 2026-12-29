package installer

// Ported from src/utils/shell/execute_test.go. External package: the two
// white-box seams are now exported harness knobs — shell.SetCommandTimeout,
// shell.SetStdinReader, shell.SetOsExit.

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"feralos/src/utils/shell"
)

// Environment knobs driving the failure-handling branches (constants to keep
// goconst quiet and the tests readable).
const (
	envIgnoreErrors   = "SKEA_IGNORE_ERRORS"
	envNonInteractive = "SKEA_NONINTERACTIVE"

	// promptText is the interactive ask-loop prompt (asserted to prove the
	// branch was actually reached).
	promptText = "Options: [s]top, [i]gnore, [r]etry"
)

// captureOutput swaps os.Stdout for a pipe and returns a snapshot function.
// The code under test writes its logs via fmt.Printf (dynamic os.Stdout
// lookup), while child-process stdout/stderr go to internal bytes.Buffer —
// so only library logging lands in the pipe.
func captureOutput(t *testing.T) func() string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	old := os.Stdout
	os.Stdout = w
	t.Cleanup(func() {
		os.Stdout = old
		_ = w.Close()
		_ = r.Close()
	})
	return func() string {
		_ = w.Close()
		out, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("read captured output: %v", err)
		}
		return string(out)
	}
}

// setTestStdin replaces the package-global stdinReader with a strings.Reader
// and returns the underlying reader (for "nothing consumed" assertions).
func setTestStdin(t *testing.T, input string) *strings.Reader {
	t.Helper()
	inputReader := strings.NewReader(input)
	old := shell.SetStdinReader(bufio.NewReader(inputReader))
	t.Cleanup(func() { shell.SetStdinReader(old) })
	return inputReader
}

// retryCounter returns a shell command that appends one line per attempt and
// exits 3, plus a function counting the recorded attempts (t.TempDir-backed).
func retryCounter(t *testing.T) (cmd string, attempts func() int) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "attempts")
	cmd = fmt.Sprintf("printf 'x\\n' >> %q; exit 3", file)
	return cmd, func() int {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read attempts file: %v", err)
		}
		return strings.Count(string(data), "x")
	}
}

// timeoutCounter is retryCounter's hanging twin: appends one line per attempt
// then blocks in `exec sleep 5` (the exec makes sleep the process itself, so
// the timeout kill reaps it immediately instead of leaving a grandchild
// holding the stdout pipe).
func timeoutCounter(t *testing.T) (cmd string, attempts func() int) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "attempts")
	cmd = fmt.Sprintf("printf 'x\\n' >> %q; exec sleep 5", file)
	return cmd, func() int {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read attempts file: %v", err)
		}
		return strings.Count(string(data), "x")
	}
}

// setShortTimeout overrides the package command timeout (P1-2 hook) for the
// test duration.
func setShortTimeout(t *testing.T) {
	t.Helper()
	old := shell.SetCommandTimeout(100 * time.Millisecond)
	t.Cleanup(func() { shell.SetCommandTimeout(old) })
}

func TestExecuteCmdSuccess(t *testing.T) {
	snapshot := captureOutput(t)
	out, err := shell.ExecuteCmd("", "true")
	if err != nil {
		t.Fatalf("shell.ExecuteCmd(true) = %v, want nil", err)
	}
	if out != "" {
		t.Errorf("shell.ExecuteCmd(true) stdout = %q, want empty", out)
	}
	out, err = shell.ExecuteCmd("", "echo hello")
	if err != nil {
		t.Fatalf("shell.ExecuteCmd(echo hello) = %v, want nil", err)
	}
	if out != "hello\n" {
		t.Errorf("shell.ExecuteCmd(echo hello) stdout = %q, want %q", out, "hello\n")
	}
	if got := snapshot(); !strings.Contains(got, "CMD: echo hello") {
		t.Errorf("log output missing command line, got: %s", got)
	}
}

func TestExecuteCmdRetryThenError(t *testing.T) {
	t.Setenv(envIgnoreErrors, "")
	t.Setenv(envNonInteractive, "")
	// No env short-circuit applies: after shell.MaxRetries failed attempts the
	// code reaches the interactive ask loop — answer [i]gnore like a user.
	stdin := setTestStdin(t, "i\n")
	snapshot := captureOutput(t)
	cmd, attempts := retryCounter(t)

	out, err := shell.ExecuteCmd("", cmd)
	if err != nil {
		t.Fatalf("interactive ignore after retries = %v, want nil", err)
	}
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
	if n := attempts(); n != shell.MaxRetries {
		t.Errorf("attempts = %d, want %d (shell.MaxRetries honored)", n, shell.MaxRetries)
	}
	log := snapshot()
	if !strings.Contains(log, "[RETRY]") {
		t.Errorf("log output missing retry notice, got: %s", log)
	}
	if !strings.Contains(log, promptText) {
		t.Errorf("log output missing interactive prompt, got: %s", log)
	}
	if stdin.Len() != 0 {
		t.Error("stdin not consumed — the interactive answer was not read")
	}
}

func TestExecuteCmdArgsStdout(t *testing.T) {
	snapshot := captureOutput(t)
	out, err := shell.ExecuteCmdArgs("", "/bin/echo", "hello")
	if err != nil {
		t.Fatalf("shell.ExecuteCmdArgs(echo hello) = %v, want nil", err)
	}
	if out != "hello\n" {
		t.Errorf("ExecuteCmdArgs stdout = %q, want %q", out, "hello\n")
	}
	if got := snapshot(); !strings.Contains(got, "[stdout] hello") {
		t.Errorf("log output missing captured stdout, got: %s", got)
	}
}

func TestExecuteCmdIgnoreErrors(t *testing.T) {
	t.Setenv(envIgnoreErrors, "1")
	t.Setenv(envNonInteractive, "")
	snapshot := captureOutput(t)
	cmd, attempts := retryCounter(t)

	out, err := shell.ExecuteCmd("", cmd)
	if err != nil {
		t.Fatalf("ExecuteCmd with ignoreErrors = %v, want nil (ignore path)", err)
	}
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
	if n := attempts(); n != shell.MaxRetries {
		t.Errorf("attempts = %d, want %d (retries still happen before ignore)", n, shell.MaxRetries)
	}
	if got := snapshot(); !strings.Contains(got, "[IGNORED]") {
		t.Errorf("log output missing ignore marker, got: %s", got)
	}
}

func TestExecuteCmdNonInteractiveAbort(t *testing.T) {
	t.Setenv(envIgnoreErrors, "")
	t.Setenv(envNonInteractive, "1")
	stdin := setTestStdin(t, "SHOULD-NOT-BE-READ\n")
	snapshot := captureOutput(t)
	cmd, attempts := retryCounter(t)

	_, err := shell.ExecuteCmd("", cmd)
	if err == nil {
		t.Fatal("ExecuteCmd in non-interactive mode (default decision) = nil, want error")
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("after %d attempts", shell.MaxRetries)) {
		t.Errorf("error %q missing attempt count", err)
	}
	if n := attempts(); n != shell.MaxRetries {
		t.Errorf("attempts = %d, want %d", n, shell.MaxRetries)
	}
	if remaining := stdin.Len(); remaining == 0 {
		t.Error("stdin was consumed — non-interactive path must not read stdin")
	}
	if got := snapshot(); strings.Contains(got, promptText) {
		t.Error("interactive prompt shown in non-interactive mode")
	}
}

func TestExecuteCmdNonInteractiveFailsLoud(t *testing.T) {
	// ADR-016: SKEA_NONINTERACTIVE=1 alone (no best-effort flag) = the
	// failed step ABORTS — there is no human to ask and the ignoreErrors
	// flag was not set. The former SKEA_NONINTERACTIVE_DECISION=ignore
	// second gate was removed (it duplicated SKEA_IGNORE_ERRORS).
	t.Setenv(envIgnoreErrors, "")
	t.Setenv(envNonInteractive, "1")
	captureOutput(t)
	cmd, attempts := retryCounter(t)

	if _, err := shell.ExecuteCmd("", cmd); err == nil {
		t.Fatal("ExecuteCmd non-interactive without ignoreErrors = nil, want the abort error")
	}
	if n := attempts(); n != shell.MaxRetries {
		t.Errorf("attempts = %d, want %d", n, shell.MaxRetries)
	}
}

func TestExecuteCmdAllowFail(t *testing.T) {
	t.Setenv(envIgnoreErrors, "")
	t.Setenv(envNonInteractive, "")
	captureOutput(t)

	// allowFail returns on the FIRST failure — no retries, nil error.
	out, err := shell.ExecuteCmdWithAllowFail("", "echo out; exit 5", true, false)
	if err != nil {
		t.Fatalf("shell.ExecuteCmdWithAllowFail(allowFail) = %v, want nil", err)
	}
	if out != "out\n" {
		t.Errorf("stdout = %q, want %q", out, "out\n")
	}

	out, err = shell.ExecuteCmdArgsWithAllowFail("", "/bin/sh", []string{"-c", "echo out; exit 5"}, true, false)
	if err != nil {
		t.Fatalf("shell.ExecuteCmdArgsWithAllowFail(allowFail) = %v, want nil", err)
	}
	if out != "out\n" {
		t.Errorf("stdout = %q, want %q", out, "out\n")
	}
}

func TestInteractiveInvalidThenIgnore(t *testing.T) {
	t.Setenv(envIgnoreErrors, "")
	t.Setenv(envNonInteractive, "")
	setTestStdin(t, "junk\ni\n")
	captureOutput(t)
	cmd, _ := retryCounter(t)

	if _, err := shell.ExecuteCmd("", cmd); err != nil {
		t.Fatalf("interactive invalid-then-ignore = %v, want nil", err)
	}
}

// TestChrootBranchAllowFail covers the chroot exec branch WITHOUT running
// chroot(2) for real: a nonexistent chroot dir fails instantly (start error,
// deterministic as root and non-root alike) and allowFail swallows it on the
// first attempt. Executing a real chroot inside unit tests is out of scope.
func TestChrootBranchAllowFail(t *testing.T) {
	t.Setenv(envIgnoreErrors, "")
	t.Setenv(envNonInteractive, "")
	captureOutput(t)

	if _, err := shell.ExecuteCmdWithAllowFail("/nonexistent-feralos-test-chroot", "true", true, false); err != nil {
		t.Fatalf("chroot branch with allowFail = %v, want nil", err)
	}
	if _, err := shell.ExecuteCmdArgsWithAllowFail("/nonexistent-feralos-test-chroot", "/bin/true", nil, true, false); err != nil {
		t.Fatalf("chroot args branch with allowFail = %v, want nil", err)
	}
}

func TestSetCaller(t *testing.T) {
	snapshot := captureOutput(t)
	shell.SetCaller("testpkg")
	defer shell.SetCaller("")
	if shell.GetCaller() != "testpkg" {
		t.Errorf("shell.GetCaller() = %q, want %q", shell.GetCaller(), "testpkg")
	}
	if _, err := shell.ExecuteCmd("", "true"); err != nil {
		t.Fatalf("shell.ExecuteCmd(true) = %v, want nil", err)
	}
	if got := snapshot(); !strings.Contains(got, "[testpkg]") {
		t.Errorf("log output missing caller prefix, got: %s", got)
	}
}

// TestExecuteCmdStopAbortsViaHook covers the P2-1 exit hook: answering 's'
// in the ask loop reaches the single abort point and calls osExit(1) —
// captured via the overridable hook instead of killing the test process.
func TestExecuteCmdStopAbortsViaHook(t *testing.T) {
	t.Setenv(envIgnoreErrors, "")
	t.Setenv(envNonInteractive, "")
	setTestStdin(t, "s\n")
	snapshot := captureOutput(t)
	cmd, _ := retryCounter(t)

	exitCode := -1
	aborted := false
	oldExit := shell.SetOsExit(func(code int) {
		exitCode = code
		aborted = true
		panic("osExit-under-test")
	})
	t.Cleanup(func() { shell.SetOsExit(oldExit) })

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Error("osExit hook did not abort the flow (no panic propagated)")
			}
		}()
		_, _ = shell.ExecuteCmd("", cmd)
	}()

	if !aborted {
		t.Fatal("osExit hook never called — 'stop' did not reach the abort point")
	}
	if exitCode != 1 {
		t.Errorf("osExit code = %d, want 1", exitCode)
	}
	if got := snapshot(); !strings.Contains(got, "[CRITICAL] Script aborted by user.") {
		t.Errorf("log output missing abort notice, got: %s", got)
	}
}

// TestExecuteCmdTimeoutRetryThenError covers P1-2: a hanging command is
// killed at the command timeout, the wrapped error flows through the standard
// retry path (3 attempts), and the final non-interactive abort error mentions
// the timeout.
func TestExecuteCmdTimeoutRetryThenError(t *testing.T) {
	t.Setenv(envIgnoreErrors, "")
	t.Setenv(envNonInteractive, "1")
	setShortTimeout(t)
	snapshot := captureOutput(t)
	cmd, attempts := timeoutCounter(t)

	_, err := shell.ExecuteCmd("", cmd)
	if err == nil {
		t.Fatal("shell.ExecuteCmd(hanging, non-interactive abort) = nil, want error")
	}
	if !strings.Contains(err.Error(), "command timed out after 100ms") {
		t.Errorf("error %q missing timeout wrap", err)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("after %d attempts", shell.MaxRetries)) {
		t.Errorf("error %q missing attempt count", err)
	}
	if n := attempts(); n != shell.MaxRetries {
		t.Errorf("attempts = %d, want %d (timeout flows through the retry path)", n, shell.MaxRetries)
	}
	if got := snapshot(); !strings.Contains(got, "[RETRY]") {
		t.Errorf("log output missing retry notice, got: %s", got)
	}
}

// TestExecuteCmdTimeoutAllowFail proves the allow-fail short-circuit fires on
// a timeout-killed attempt (returns nil on the FIRST attempt).
func TestExecuteCmdTimeoutAllowFail(t *testing.T) {
	t.Setenv(envIgnoreErrors, "")
	t.Setenv(envNonInteractive, "")
	setShortTimeout(t)
	captureOutput(t)
	cmd, attempts := timeoutCounter(t)

	out, err := shell.ExecuteCmdWithAllowFail("", cmd, true, false)
	if err != nil {
		t.Fatalf("shell.ExecuteCmdWithAllowFail(timeout) = %v, want nil (allowFail swallows the kill)", err)
	}
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
	if n := attempts(); n != 1 {
		t.Errorf("attempts = %d, want 1 (allowFail returns on first failure)", n)
	}
}

// TestExecuteCmdTimeoutIgnoreErrors proves ignoreErrors still wins after the
// timeout-driven retries: nil error, 3 attempts, [IGNORED] marker.
func TestExecuteCmdTimeoutIgnoreErrors(t *testing.T) {
	t.Setenv(envIgnoreErrors, "1")
	t.Setenv(envNonInteractive, "")
	setShortTimeout(t)
	snapshot := captureOutput(t)
	cmd, attempts := timeoutCounter(t)

	out, err := shell.ExecuteCmd("", cmd)
	if err != nil {
		t.Fatalf("shell.ExecuteCmd(timeout, ignoreErrors) = %v, want nil (ignore path)", err)
	}
	if out != "" {
		t.Errorf("stdout = %q, want empty", out)
	}
	if n := attempts(); n != shell.MaxRetries {
		t.Errorf("attempts = %d, want %d", n, shell.MaxRetries)
	}
	log := snapshot()
	if !strings.Contains(log, "[IGNORED]") {
		t.Errorf("log output missing ignore marker, got: %s", log)
	}
	if !strings.Contains(log, "command timed out after 100ms") {
		t.Errorf("log output missing timeout detail in ignored error, got: %s", log)
	}
}

// TestExecuteCmdArgsTimeout proves the no-shell (args) flavor uses the same
// context-bounded execution path.
func TestExecuteCmdArgsTimeout(t *testing.T) {
	t.Setenv(envIgnoreErrors, "")
	t.Setenv(envNonInteractive, "1")
	setShortTimeout(t)
	captureOutput(t)

	attemptsFile := filepath.Join(t.TempDir(), "attempts")
	_, err := shell.ExecuteCmdArgs("", "/bin/sh", "-c", fmt.Sprintf("printf 'x\\n' >> %q; exec sleep 5", attemptsFile))
	if err == nil {
		t.Fatal("shell.ExecuteCmdArgs(hanging) = nil, want error")
	}
	if !strings.Contains(err.Error(), "command timed out after 100ms") {
		t.Errorf("error %q missing timeout wrap", err)
	}
	data, readErr := os.ReadFile(attemptsFile)
	if readErr != nil {
		t.Fatalf("read attempts file: %v", readErr)
	}
	if n := strings.Count(string(data), "x"); n != shell.MaxRetries {
		t.Errorf("attempts = %d, want %d", n, shell.MaxRetries)
	}
}
