package daemon

import (
	"testing"
	"time"
)

func TestDebouncedLinkAndWake(t *testing.T) {
	var d linkDetector
	now := time.Now()
	for _, tc := range []struct {
		s               string
		seconds         int
		changed, online bool
	}{
		{"wifi", 0, false, true}, {"", 3, false, false}, {"wifi", 6, false, true},
		{"lan", 9, false, true}, {"lan", 12, true, true}, {"lan", 15, false, true},
		{"", 18, false, false}, {"", 21, true, false}, {"lan", 24, false, true}, {"lan", 27, true, true},
		{"lan", 3600, true, true}, {"lan", 3603, false, true},
	} {
		changed, online := d.observe(now.Add(time.Duration(tc.seconds)*time.Second), tc.s)
		if changed != tc.changed || online != tc.online {
			t.Fatal(tc, changed, online)
		}
	}
}
