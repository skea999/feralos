package firstboot

// Harness-owned replica of the pure helpers of the firstBoot/tpm program
// (RepoDirBase, FilterCmdlineComments, ShellSingleQuote). The harness is a
// SEPARATE program and must never import the installer module (owner
// directive 2026-12-30): these are independent harness implementations of
// the same contracts, exercised by the replicated test cases in this package.

import "strings"

// RepoDirBase strips the trailing <branch>/<repo> path segments of an
// Alpine repository URL (…/v3.24/main → … ; …/edge/community → …/edge)
// and reports failure for degenerate URLs.
func RepoDirBase(repoURL string) (string, bool) {
	parts := strings.Split(repoURL, "/")
	if len(parts) < 3 {
		return "", false
	}
	return strings.Join(parts[:len(parts)-2], "/"), true
}

// FilterCmdlineComments drops comment lines (leading '#' after optional
// whitespace) before the value reaches efi-mkuki -c; remaining lines join
// with a space. The edge TrimSpace keeps the no-marker case byte-identical
// to plain TrimSpace()+pass-through.
func FilterCmdlineComments(content string) string {
	kept := make([]string, 0, strings.Count(content, "\n")+1)
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, " "))
}

// ShellSingleQuote renders s as a POSIX single-quoted shell literal
// (embedded single quotes become the `'\”` escape).
func ShellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}
