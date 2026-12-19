package table

import (
	"testing"
	"unicode/utf8"
)

func TestTruncateASCIIAndCJK(t *testing.T) {
	if got := Truncate("hello", 10); got != "hello" {
		t.Fatal(got)
	}
	got := Truncate("abcdefghijklmnopqrstuvwxyz", 8)
	if DisplayWidth(got) != 8 {
		t.Fatalf("width=%d %q", DisplayWidth(got), got)
	}
	if !hasEllipsis(got) {
		t.Fatalf("expected ellipsis %q", got)
	}
	got = Truncate("用户回合用户回合用户回合", 8)
	if DisplayWidth(got) > 8 {
		t.Fatalf("cjk width=%d %q", DisplayWidth(got), got)
	}
}

func hasEllipsis(s string) bool {
	for _, r := range s {
		if r == '…' {
			return true
		}
	}
	return false
}

func TestTruncateDisplayClusters(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		width       int
		ell, want   string
	}{
		{"non-style CSI", "\x1b[2Kabcdef", 4, "…", "\x1b[2Kabc…"},
		{"colored CJK", Ember("中文名称", true), 5, "…", Ember("中文", true) + "…"},
		{"styled suffix", "ok " + Bold("中文", true), 4, "…", "ok …"},
		{"short styled", Lemon("ab", true), 2, "…", Lemon("ab", true)},
		{"mixed styles", Bold("ab", true) + Dim("cdxyz", true), 4, "…", Bold("ab", true) + Dim("c", true) + "…"},
		{"combining accent", Bold("e\u0301xyz", true), 2, "…", Bold("e\u0301", true) + "…"},
		{"combining spacing", "क\u093Exyz", 2, "…", "…"},
		{"ZWJ", "a👩‍💻more", 5, "…", "a…"},
		{"skin tone", "a👍🏽more", 4, "…", "a…"},
		{"flag", "a🇨🇳more", 3, "…", "a…"},
		{"keycap", "1\ufe0f\u20e3more", 2, "…", "1\ufe0f\u20e3…"},
		{"colored ellipsis", "abcdef", 2, Bold("...", true), Bold("..", true)},
		{"narrow ellipsis", "abcdef", 2, "👩‍💻", ""},
		{"ASCII ellipsis", "abcdef", 2, "...", ".."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := TruncateEllipsis(tc.input, tc.width, tc.ell)
			if got != tc.want || DisplayWidth(got) > tc.width || !utf8.ValidString(got) {
				t.Fatalf("got %q width %d, want %q", got, DisplayWidth(got), tc.want)
			}
		})
	}
}

func TestWrapKeepsDisplayClusters(t *testing.T) {
	for _, cluster := range []string{Ember("中", true), "e\u0301", "👩‍💻", "👍🏽", "🇨🇳"} {
		width := DisplayWidth(cluster)
		got := Wrap("a"+cluster+"b", width)
		if len(got) != 3 || got[0] != "a" || got[1] != cluster || got[2] != "b" {
			t.Errorf("cluster %q wrapped as %q", cluster, got)
		}
	}
}
