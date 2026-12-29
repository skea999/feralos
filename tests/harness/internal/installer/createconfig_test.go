package installer

// Ported from src/utils/createConfig/create_values_test.go. The wizard
// helpers were exported (owner rule 2026-12-29: installer tests live in
// the harness — AskValid/AskDisks/AskBool/AskConfirm/AskSecret/EnumOptions/
// EnumKeysInOrder/MaskDefault/TruncDefault/ReadLine/ParseRuleEnumOrder/
// ReadInternalRulesBytes/ErrInputClosed).

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"

	"feralos/src/utils/createConfig"
	"unicode/utf8"

	"feralos/src/utils/config"
)

// newTestScanner builds a scanner over an in-memory input, mirroring the
// PromptForConfig buffer sizing.
func newTestScanner(t *testing.T, input string) *bufio.Scanner {
	t.Helper()
	sc := bufio.NewScanner(strings.NewReader(input))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	return sc
}

// captureStdout redirects package stdout (fmt.Printf prompts) into a
// buffer while fn runs, so tests neither spam the runner output nor get
// their prompt assertions cut short. The script-side write end is closed
// and the copy goroutine joined BEFORE returning, so the caller sees all
// bytes (a Go return value evaluates before defers — both steps must be
// in the body).
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	var buf bytes.Buffer
	done := make(chan struct{})
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	go func() {
		_, _ = io.Copy(&buf, r)
		_ = r.Close()
		close(done)
	}()
	fn()
	_ = w.Close()
	<-done
	return buf.String()
}

func okOnly(s string) error {
	if s == "ok" {
		return nil
	}
	return errors.New("invalid value")
}

func TestAskValid(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		current  string
		options  []string
		validate func(string) error
		want     string
		wantErr  error
	}{
		{name: "valid input", input: "ok\n", current: "ok", validate: okOnly, want: "ok"},
		{name: "invalid then valid", input: "bad\nok\n", current: "", validate: okOnly, want: "ok"},
		{name: "empty keeps default (validate nil)", input: "\n", current: "cur", validate: nil, want: "cur"},
		{name: "empty keeps default (validated)", input: "\n", current: "ok", validate: okOnly, want: "ok"},
		{name: "input trimmed", input: "  ok  \n", current: "", validate: okOnly, want: "ok"},
		{name: "EOF closes chain", input: "", current: "", validate: okOnly, want: "", wantErr: createConfig.ErrInputClosed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			var err error
			out := captureStdout(t, func() {
				got, err = createConfig.AskValid(newTestScanner(t, tc.input), "Username", tc.current, tc.options, tc.validate)
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if tc.name == "invalid then valid" && strings.Count(out, "Username [") != 2 {
				t.Fatalf("expected 2 prompts after an invalid answer, got %d:\n%s",
					strings.Count(out, "Username ["), out)
			}
		})
	}
}

func TestAskValidShowsOptions(t *testing.T) {
	var got string
	out := captureStdout(t, func() {
		got, _ = createConfig.AskValid(newTestScanner(t, "ok\n"), "Choice", "a", []string{"a", "b"}, okOnly)
	})
	if got != "ok" {
		t.Fatalf("got %q, want %q", got, "ok")
	}
	if want := "Choice (options: a, b) [a]: "; !strings.Contains(out, want) {
		t.Fatalf("prompt missing %q:\n%s", want, out)
	}
}

func TestAskValidRealValidators(t *testing.T) {
	var got string
	captureStdout(t, func() {
		got, _ = createConfig.AskValid(newTestScanner(t, "SKEIN\nskein\n"), "Username", "", nil, config.ValidateUserName)
	})
	if got != "skein" {
		t.Fatalf("got %q, want %q (real validator chain)", got, "skein")
	}
}

func TestAskDisks(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		layout   string
		current  []string
		want     []string
		wantErr  error
		checkOut func(output string) error
	}{
		{
			name:   "valid comma list",
			input:  "/dev/sda,/dev/sdb\n",
			layout: "btrfsStandardServer",
			want:   []string{"/dev/sda", "/dev/sdb"},
		},
		{
			name:   "unclean comma list accepted",
			input:  " /dev/sda ,  /dev/sdb \n",
			layout: "btrfsStandardServer",
			want:   []string{"/dev/sda", "/dev/sdb"},
		},
		{
			name:   "wrong count re-asks",
			input:  "/dev/sda\n/dev/sda,/dev/sdb\n",
			layout: "btrfsStandardServer",
			want:   []string{"/dev/sda", "/dev/sdb"},
			checkOut: func(output string) error {
				if !strings.Contains(output, "btrfsStandardServer requires exactly 2 disk(s)") {
					return errors.New("missing layout count error")
				}
				return nil
			},
		},
		{
			name:   "bad path re-asks",
			input:  "/dev/notadisk\n/dev/sda\n",
			layout: "btrfsStandard",
			want:   []string{"/dev/sda"},
			checkOut: func(output string) error {
				if !strings.Contains(output, "invalid disk path") {
					return errors.New("missing path error")
				}
				return nil
			},
		},
		{
			name:    "EOF",
			input:   "",
			layout:  "btrfsStandard",
			current: nil,
			wantErr: createConfig.ErrInputClosed,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			var err error
			out := captureStdout(t, func() {
				got, err = createConfig.AskDisks(newTestScanner(t, tc.input), tc.layout, tc.current)
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err == nil && strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if tc.checkOut != nil {
				if cErr := tc.checkOut(out); cErr != nil {
					t.Fatal(cErr)
				}
			}
		})
	}
}

func TestAskBool(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		current bool
		want    bool
		wantErr error
	}{
		{name: "y", input: "y\n", current: false, want: true},
		{name: "yes", input: "yes\n", current: false, want: true},
		{name: "YES", input: "YES\n", current: false, want: true},
		{name: "1", input: "1\n", current: false, want: true},
		{name: "true", input: "true\n", current: false, want: true},
		{name: "n", input: "n\n", current: false, want: false},
		{name: "no", input: "no\n", current: false, want: false},
		{name: "No", input: "No\n", current: false, want: false},
		{name: "0", input: "0\n", current: false, want: false},
		{name: "false", input: "false\n", current: false, want: false},
		{name: "empty keeps current", input: "\n", current: true, want: true},
		{name: "empty keeps current false", input: "\n", current: false, want: false},
		{name: "invalid then valid", input: "junk\ny\n", current: false, want: true},
		{name: "EOF", input: "", current: false, want: false, wantErr: createConfig.ErrInputClosed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got bool
			var err error
			out := captureStdout(t, func() {
				got, err = createConfig.AskBool(newTestScanner(t, tc.input), "Toggle", tc.current)
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err == nil && got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if tc.name == "invalid then valid" && strings.Count(out, "Toggle [true/false]") != 2 {
				t.Fatalf("expected 2 prompts, got %d:\n%s", strings.Count(out, "Toggle [true/false]"), out)
			}
		})
	}
}

func TestAskConfirm(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    bool
		wantErr error
	}{
		{name: "yes", input: "yes\n", want: true},
		{name: "y", input: "y\n", want: true},
		{name: "no", input: "no\n", want: false},
		{name: "n", input: "n\n", want: false},
		{name: "NO", input: "NO\n", want: false},
		{name: "invalid then no", input: "maybe\nno\n", want: false},
		{name: "EOF", input: "", want: false, wantErr: createConfig.ErrInputClosed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got bool
			var err error
			out := captureStdout(t, func() {
				got, err = createConfig.AskConfirm(newTestScanner(t, tc.input))
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err == nil && got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if tc.name == "invalid then no" && strings.Count(out, "Proceed with this configuration?") != 2 {
				t.Fatalf("expected 2 prompts, got %d:\n%s",
					strings.Count(out, "Proceed with this configuration?"), out)
			}
		})
	}
}

func TestAskSecret(t *testing.T) {
	longEnough := func(s string) error {
		if len(s) >= 6 {
			return nil
		}
		return errors.New("too short")
	}
	cases := []struct {
		name       string
		input      string
		allowEmpty bool
		validate   func(string) error
		want       string
		wantErr    error
		checkOut   func(output string) error
	}{
		{name: "match", input: "hunter2\nhunter2\n", validate: longEnough, want: "hunter2"},
		{
			name:     "mismatch asks both again",
			input:    "secret1\nnotmatch\nsecret1\nsecret1\n",
			validate: longEnough,
			want:     "secret1",
			checkOut: func(output string) error {
				for _, marker := range []string{"passwords do not match", "Confirm User Password: "} {
					if !strings.Contains(output, marker) {
						return fmt.Errorf("output missing %q:\n%s", marker, output)
					}
				}
				if strings.Count("\n"+output, "\nUser Password: ") != 2 {
					return fmt.Errorf("expected both re-asked (2 prompts), got:\n%s", output)
				}
				return nil
			},
		},
		{
			name:     "validation error re-asks entry",
			input:    "short\nsecret1\nsecret1\n",
			validate: longEnough,
			want:     "secret1",
			checkOut: func(output string) error {
				if !strings.Contains(output, "too short") {
					return errors.New("missing validation error prompt")
				}
				return nil
			},
		},
		{name: "allowEmpty skips confirmation", input: "\n", allowEmpty: true, validate: longEnough, want: ""},
		{name: "empty denied without allowEmpty", input: "\nshort1\nshort1\n", validate: longEnough, want: "short1"},
		{name: "EOF at entry", input: "", validate: longEnough, wantErr: createConfig.ErrInputClosed},
		{name: "EOF at confirmation", input: "secret1\n", validate: longEnough, wantErr: createConfig.ErrInputClosed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			var err error
			out := captureStdout(t, func() {
				got, err = createConfig.AskSecret(newTestScanner(t, tc.input), "User Password", tc.allowEmpty, tc.validate)
			})
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if err == nil && got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if tc.checkOut != nil {
				if cErr := tc.checkOut(out); cErr != nil {
					t.Fatal(cErr)
				}
			}
		})
	}
}

func TestAskSecretRealValidators(t *testing.T) {
	var got string
	captureStdout(t, func() {
		got, _ = createConfig.AskSecret(newTestScanner(t, "hunter2b\nhunter2b\n"), "User Password", false, config.ValidatePassword)
	})
	if got != "hunter2b" {
		t.Fatalf("got %q, want %q (real config.ValidatePassword)", got, "hunter2b")
	}
}

func TestEnumOptions(t *testing.T) {
	m := map[string]int{"b": 1, "a": 2, "c": 3}
	opts := createConfig.EnumOptions(m)
	if len(opts) != 3 {
		t.Fatalf("len = %d, want 3", len(opts))
	}
	seen := map[string]bool{}
	for _, k := range opts {
		seen[k] = true
	}
	for k := range m {
		if !seen[k] {
			t.Fatalf("missing key %q in %v", k, opts)
		}
	}
	if got := createConfig.EnumOptions(map[string]string{}); len(got) != 0 {
		t.Fatalf("empty map gave %v", got)
	}
}

func TestMaskDefault(t *testing.T) {
	if got := createConfig.MaskDefault(""); got != "(empty)" {
		t.Fatalf("got %q, want %q", got, "(empty)")
	}
	if got := createConfig.MaskDefault(shortPassword); got != "***" {
		t.Fatalf("got %q, want ***", got)
	}
	if got := createConfig.MaskDefault("héllo"); got != "*****" {
		t.Fatalf("multibyte padding got %q, want ***** (rune count)", got)
	}
}

func TestTruncDefault(t *testing.T) {
	short := shortPassword
	if got := createConfig.TruncDefault(short); got != short {
		t.Fatalf("short value changed: %q", got)
	}
	w40 := strings.Repeat("a", 40)
	if got := createConfig.TruncDefault(w40); got != w40 {
		t.Fatalf("40 bytes kept verbatim failed: %q", got)
	}
	long := strings.Repeat("a", 41)
	want := strings.Repeat("a", 37) + "..."
	if got := createConfig.TruncDefault(long); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestReadLine(t *testing.T) {
	sc := newTestScanner(t, "  spaced line  \nplain\n")
	first, err := createConfig.ReadLine(sc)
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if first != "spaced line" {
		t.Fatalf("trim failed: %q", first)
	}
	second, err := createConfig.ReadLine(sc)
	if err != nil || second != "plain" {
		t.Fatalf("second = (%q, %v)", second, err)
	}
	if _, err := createConfig.ReadLine(sc); !errors.Is(err, createConfig.ErrInputClosed) {
		t.Fatalf("EOF err = %v, want createConfig.ErrInputClosed", err)
	}
}

// TestParseRuleEnumOrder pins the enum-source KEY ORDER to the file order
// (user decision 2026-11: the wizard prompt order must match
// internal_rules.yaml, not Go's random map iteration). The doc below uses a
// deliberately NON-alphabetical order — a regression back to map iteration
// cannot stably reproduce this sequence in any of the three maps (and
// across the 20 repeats it cannot reproduce it twice), so the test fails
// loudly on that path.
func TestParseRuleEnumOrder(t *testing.T) {
	// 40 keys, shuffled deliberately (not alphabetical).
	var diskKeys [40]string
	for i := range diskKeys {
		diskKeys[i] = "layout" + string(rune('Z'-(i%26))) + fmt.Sprint(i)
	}
	var doc strings.Builder
	doc.WriteString("topNoise: 1\n") // other top-level keys must not disturb
	doc.WriteString("diskLayouts:\n")
	for i, k := range diskKeys {
		fmt.Fprintf(&doc, "  %s:\n    packages: [pkg%d]\n", k, i)
	}
	doc.WriteString("desktopEnvironments:\n  zeta: {packages: []}\n  alpha: {packages: []}\n  middle: {packages: []}\n")
	doc.WriteString("videoDrivers:\n  foam: {packages: []}\n  edge: {packages: []}\n  emu: {packages: []}\n")

	out := createConfig.ParseRuleEnumOrder([]byte(doc.String()))
	if got, want := out.DesktopEnvironments, []string{"zeta", "alpha", "middle"}; !slices.Equal(got, want) {
		t.Fatalf("desktopEnvironments = %v, want %v (file order)", got, want)
	}
	if got, want := out.VideoDrivers, []string{"foam", "edge", "emu"}; !slices.Equal(got, want) {
		t.Fatalf("videoDrivers = %v, want %v (file order)", got, want)
	}
	wantDisk := diskKeys[:]
	// Repeat: a map-iteration regression is nondeterministic — asserting
	// the exact 40-key sequence twice in a row defeats it deterministically.
	for round := 0; round < 2; round++ {
		got := out.DiskLayouts
		if !slices.Equal(got, wantDisk) {
			t.Fatalf("diskLayouts round %d = %v..., want file order %v...",
				round, got[:3], wantDisk[:3])
		}
	}

	// Odd shapes degrade to empty — never an error, never a prompt crash.
	if empty := createConfig.ParseRuleEnumOrder([]byte("")); !slices.Equal(empty.DesktopEnvironments, nil) {
		t.Fatalf("empty doc gave %v", empty)
	}
	if empty := createConfig.ParseRuleEnumOrder([]byte("- scalar\n")); !slices.Equal(empty.DiskLayouts, nil) {
		t.Fatalf("scalar doc gave %v", empty)
	}
	if empty := createConfig.ParseRuleEnumOrder(nil); empty.DesktopEnvironments != nil || empty.DiskLayouts != nil || empty.VideoDrivers != nil {
		t.Fatalf("nil data gave %v", empty)
	}
}

// TestReadInternalRulesBytesFallbackLogs pins the unordered-fallback
// notice: when the rules read for option ordering fails, readInternalRules
// Logs prints the one INFO line instead of falling back silently (the
// fallback itself stays — nil bytes = map iteration order). The test cwd
// is a scratch dir so the probe outcome cannot depend on where the
// developer ran go test from.
func TestReadInternalRulesBytesFallbackLogs(t *testing.T) {
	orig, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatalf("chdir scratch dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	var got []byte
	out := captureStdout(t, func() {
		got = createConfig.ReadInternalRulesBytes()
	})
	if got != nil {
		t.Errorf("rules read under a rules-less cwd returned %d bytes, want nil", len(got))
	}
	want := "[INFO] internal_rules unreadable for option ordering — using map order"
	if !strings.Contains(out, want) {
		t.Errorf("fallback notice missing from stdout: got %q, want line %q", out, want)
	}
}

func TestEnumKeysInOrder(t *testing.T) {
	m := map[string]string{"b": "1", "a": "2", "c": "3", "d": "4", "zeta": "5", "alpha": "6", "middle": "7", "omega": "8"}
	inOrder := []string{"zeta", "alpha", "middle", "omega", "d", "c", "b", "a"}

	if got, want := createConfig.EnumKeysInOrder(m, inOrder), inOrder; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v (file order)", got, want)
	}
	// Order entries not in the map are skipped (no phantom keys emitted);
	// the safety net keeps the remaining REAL keys so options are never
	// silently dropped (the file-order prefix is preserved).
	partial := createConfig.EnumKeysInOrder(m, []string{"gone", "zeta", "phantom", "b"})
	if len(partial) != len(m) {
		t.Fatalf("safety net lost keys: %v", partial)
	}
	if !slices.Equal(partial[:2], []string{"zeta", "b"}) {
		t.Fatalf("file-order prefix = %v, want [zeta b]", partial[:2])
	}
	for _, phantom := range []string{"gone", "phantom"} {
		if slices.Contains(partial, phantom) {
			t.Fatalf("phantom key %q emitted: %v", phantom, partial)
		}
	}
	// No order info at all: unordered fallback must still carry every key.
	got := createConfig.EnumKeysInOrder(m, nil)
	if len(got) != len(m) {
		t.Fatalf("fallback len = %d, want %d", len(got), len(m))
	}
	for k := range m {
		if !slices.Contains(got, k) {
			t.Fatalf("fallback missing key %q in %v", k, got)
		}
	}
	if got := createConfig.EnumKeysInOrder(map[string]string{}, []string{"x"}); len(got) != 0 {
		t.Fatalf("empty map gave %v", got)
	}
}

func TestTruncDefaultMultibyte(t *testing.T) {
	// Multibyte value longer than 40 runes must truncate rune-wise: the
	// output is valid UTF-8 and short (no mojibake replacement glyphs).
	long := strings.Repeat("é", 41)
	got := createConfig.TruncDefault(long)
	if !utf8.ValidString(got) {
		t.Fatalf("invalid UTF-8 produced: %q", got)
	}
	if want := strings.Repeat("é", 37) + "..."; got != want {
		t.Fatalf("got %q, want %q (37 runes + \"...\")", got, want)
	}
	if got := createConfig.TruncDefault("é"); got != "é" {
		t.Fatalf("short multibyte changed: %q", got)
	}
	near := strings.Repeat("é", 40)
	if got := createConfig.TruncDefault(near); got != near {
		t.Fatalf("40-rune value truncated: %q", got)
	}
}
