package features

import "testing"

// TestInstalledVersion pins the `apk info <name>` parser used for the
// edgeProtect pins: the first line = `<name>-<version> description:`; the
// name itself may contain dashes (clamav-libs), a protect entry must not
// match a longer sibling line (clamav vs clamav-libs), and the version
// keeps its full shape (flatpak's _git date, the -r pkgrel).
func TestInstalledVersion(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want string
	}{
		{
			name: "clamav-libs",
			out:  "clamav-libs-1.4.7-r0 description:\nAn anti-virus toolkit for UNIX eis-ng backport (libraries)\n",
			want: "1.4.7-r0",
		},
		{
			name: "flatpak",
			out:  "flatpak-1.16.6_git20261120-r0 description:\nApplication deployment framework\n",
			want: "1.16.6_git20261120-r0",
		},
		{
			name: "freshclam",
			out:  "freshclam-1.4.7-r0 description:\nClamAV updater\n",
			want: "1.4.7-r0",
		},
		{
			// the protect entry "clamav" must NOT take the clamav-libs line
			name: "clamav",
			out:  "clamav-libs-1.4.7-r0 description:\nlibraries\n",
			want: "",
		},
		{
			// description text carries the version-shaped string too
			name: "mesa",
			out:  "mesa-26.3.2-r0 description:\nMesa DRI libraries: version 26.3.2-r0 for OpenGL\n",
			want: "26.3.2-r0",
		},
		{
			name: "missing",
			out:  "ERROR: unable to select packages:\n",
			want: "",
		},
		{
			name: "empty",
			out:  "",
			want: "",
		},
	}
	for _, c := range cases {
		if got := installedVersion(c.out, c.name); got != c.want {
			t.Errorf("installedVersion(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}
