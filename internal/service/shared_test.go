package service

import "testing"

func TestClockMinutes(t *testing.T) {
	for in, want := range map[string]int{"00:00": 0, "08:45": 525, "23:59": 1439} {
		if got, ok := clockMinutes(in); !ok || got != want {
			t.Errorf("clockMinutes(%q) = %d, %v; want %d", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "8", "25:00", "10:75", "abc"} {
		if _, ok := clockMinutes(bad); ok {
			t.Errorf("clockMinutes(%q) should fail", bad)
		}
	}
}

func TestOverlap(t *testing.T) {
	// 08:00-08:45 against 08:45-09:30 only touch: no overlap
	if overlap(480, 525, 525, 570) {
		t.Error("touching periods must not overlap")
	}
	if !overlap(480, 540, 525, 570) {
		t.Error("08:00-09:00 and 08:45-09:30 overlap")
	}
}
