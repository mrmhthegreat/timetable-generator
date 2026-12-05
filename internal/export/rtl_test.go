package export

import "testing"

func TestPrepareRTL(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"Latin text is untouched", "Math 101 (Room 4)", "Math 101 (Room 4)"},
		// beh beh: initial form + final form, then drawn right to left
		{"two joined letters", "\u0628\u0628", "\uFE90\uFE91"},
		// a lone letter takes its isolated form
		{"isolated letter", "\u0628", "\uFE8F"},
		// lam + alef becomes one ligature
		{"lam alef", "\u0644\u0627", "\uFEFB"},
		// an alef does not join the letter after it: both stay isolated, drawn right to left
		{"right-joining letter", "\u0627\u0628", "\uFE8F\uFE8D"},
		// Arabic first, so the paragraph is right to left: the Latin word moves to the left
		{"mixed, Arabic first", "\u0628 Math", "Math \uFE8F"},
		// Latin first: the paragraph stays left to right
		{"mixed, Latin first", "Math \u0628", "Math \uFE8F"},
		{"brackets are mirrored", "(\u0628)", "(\uFE8F)"},
	}
	for _, c := range cases {
		if got := PrepareRTL(c.in); got != c.want {
			t.Errorf("%s: PrepareRTL(%q) = %+q, want %+q", c.name, c.in, got, c.want)
		}
	}
}

func TestUrduLettersAreNotLostInTheBundledFont(t *testing.T) {
	// heh goal (U+06C1) is missing from DejaVu; it must be replaced, not left to draw as a blank box
	got := []rune(PrepareRTL("\u06C1"))
	if len(got) != 1 || got[0] == 0x06C1 || got[0] == 0xFBA6 {
		t.Fatalf("heh goal was not substituted: %+q", string(got))
	}
}
