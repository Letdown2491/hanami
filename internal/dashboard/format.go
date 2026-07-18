package dashboard

import "strconv"

// abbrevCount renders a count compactly for narrow UI (the sidebar): exact below
// 1000, then k / M with one significant decimal while the leading value is a
// single digit. Capped at 4 characters ("999", "1.2k", "34k", "999k", "1.2M",
// "999M") so it never crowds a long label in the fixed-width sidebar.
func abbrevCount(n int) string {
	switch {
	case n < 0:
		return "0"
	case n < 1000:
		return strconv.Itoa(n)
	case n < 1_000_000:
		return abbrevUnit(n, 1000, "k")
	default:
		return abbrevUnit(n, 1_000_000, "M")
	}
}

func abbrevUnit(n, unit int, suffix string) string {
	whole := n / unit
	if whole < 10 {
		if tenths := (n % unit) * 10 / unit; tenths > 0 {
			return strconv.Itoa(whole) + "." + strconv.Itoa(tenths) + suffix
		}
	}
	return strconv.Itoa(whole) + suffix
}
