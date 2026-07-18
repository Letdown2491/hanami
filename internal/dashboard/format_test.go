package dashboard

import "testing"

func TestAbbrevCount(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want string
	}{
		{0, "0"}, {7, "7"}, {295, "295"}, {999, "999"},
		{1000, "1k"}, {1200, "1.2k"}, {1250, "1.2k"}, {9990, "9.9k"},
		{10000, "10k"}, {34000, "34k"}, {999000, "999k"},
		{1_000_000, "1M"}, {1_200_000, "1.2M"}, {12_000_000, "12M"},
	} {
		if got := abbrevCount(tc.n); got != tc.want {
			t.Errorf("abbrevCount(%d) = %q, want %q", tc.n, got, tc.want)
		}
		if len(abbrevCount(tc.n)) > 4 {
			t.Errorf("abbrevCount(%d) = %q exceeds 4 chars", tc.n, abbrevCount(tc.n))
		}
	}
}
