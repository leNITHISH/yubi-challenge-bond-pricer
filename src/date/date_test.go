package date

import (
	"testing"
	"time"
)

func mustParse(t *testing.T, s string) Date {
	t.Helper()
	d, err := Parse(s)
	if err != nil {
		t.Fatalf("Parse(%q): %v", s, err)
	}
	return d
}

func TestParseRejects(t *testing.T) {
	for _, s := range []string{
		"2023-02-29", // not a leap year
		"2023-02-30",
		"2024-04-31",
		"2023-13-01",
		"2023/01/01",
		"14-12-2024",
		"",
		"1899-12-31", // outside accepted range
		"2201-01-01",
	} {
		if d, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) = %v, want an error", s, d)
		}
	}
}

// Every day from 1990 to 2060 survives Date -> YMD -> Date, and consecutive
// days differ by exactly 1.
func TestRoundTrip(t *testing.T) {
	start := mustParse(t, "1990-01-01")
	end := mustParse(t, "2060-12-31")
	for d := start; d <= end; d++ {
		y, m, dd := d.YMD()
		back, err := New(y, m, dd)
		if err != nil || back != d {
			t.Fatalf("%v: round trip gave %v, %v", d, back, err)
		}
		if d.String() != time.Date(y, m, dd, 0, 0, 0, 0, time.UTC).Format("2006-01-02") {
			t.Fatalf("%v: String mismatch", d)
		}
	}
}

func TestLeapYears(t *testing.T) {
	for y, want := range map[int]bool{1900: false, 2000: true, 2023: false, 2024: true, 2100: false} {
		if IsLeap(y) != want {
			t.Errorf("IsLeap(%d) = %v, want %v", y, !want, want)
		}
	}
}

// Weekdays named in the SEBI master circular (Oct 2025), Chapter III, Table 1.
func TestWeekdaysFromSEBIExample(t *testing.T) {
	tests := map[string]time.Weekday{
		"2020-12-14": time.Monday,
		"2024-12-14": time.Saturday,
		"2024-12-16": time.Monday,
		"2025-12-14": time.Sunday,
		"2025-12-12": time.Friday,
	}
	for s, want := range tests {
		if got := mustParse(t, s).Weekday(); got != want {
			t.Errorf("%s is %v, want %v", s, got, want)
		}
	}
}

func TestAddMonths(t *testing.T) {
	tests := []struct {
		from string
		n    int
		want string
	}{
		{"2024-01-31", 1, "2024-02-29"}, // clamp, leap year
		{"2023-01-31", 1, "2023-02-28"}, // clamp, non-leap
		{"2024-08-31", 1, "2024-09-30"},
		{"2024-12-14", 6, "2025-06-14"},
		{"2025-06-14", -6, "2024-12-14"},
		{"2024-02-29", 12, "2025-02-28"},
		{"2024-02-29", 48, "2028-02-29"},
		{"2025-03-31", -1, "2025-02-28"},
	}
	for _, tc := range tests {
		got, err := mustParse(t, tc.from).AddMonths(tc.n)
		if err != nil {
			t.Errorf("%s + %d months: %v", tc.from, tc.n, err)
			continue
		}
		if got.String() != tc.want {
			t.Errorf("%s + %d months = %v, want %s", tc.from, tc.n, got, tc.want)
		}
	}
}

func TestDifferenceIsActualDays(t *testing.T) {
	// 14 Dec 2023 to 14 Dec 2024 spans 29 Feb 2024: 366 days.
	if n := mustParse(t, "2024-12-14") - mustParse(t, "2023-12-14"); n != 366 {
		t.Errorf("got %d days, want 366", n)
	}
}

func TestJSONText(t *testing.T) {
	d := mustParse(t, "2024-12-16")
	b, err := d.MarshalText()
	if err != nil || string(b) != "2024-12-16" {
		t.Fatalf("%s %v", b, err)
	}
	var back Date
	if err := back.UnmarshalText(b); err != nil || back != d {
		t.Fatalf("%v %v", back, err)
	}
	if err := back.UnmarshalText([]byte("2024-02-30")); err == nil {
		t.Error("invalid date accepted")
	}
}
