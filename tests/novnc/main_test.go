package main

import "testing"

func TestQkey(t *testing.T) {
	cases := map[string]string{
		"a": "a", "A": "a", "5": "5", "enter": "ret", " ": "spc", "\n": "ret",
		"meta_l": "meta_l", "esc": "esc", "f1": "f1",
	}
	for in, want := range cases {
		if got := qkey(in); got != want {
			t.Errorf("qkey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVncHTML(t *testing.T) {
	h := vncHTML("127.0.0.1:5900")
	if !contains(h, "port=5900") || !contains(h, "autoconnect=1") {
		t.Errorf("html missing pieces: %s", h)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(s) > 0 && index(s, sub) >= 0)
}
func index(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
