package calendar

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
)

const mumbai = "../../data/calendars/in-mumbai.json"

func d(t *testing.T, s string) date.Date {
	t.Helper()
	v, err := date.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func load(t *testing.T) *Calendar {
	t.Helper()
	c, err := Load(mumbai)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// SEBI NCS master circular (Oct 2025), Ch. III Table 1:
// 14 Dec 2024 (second Saturday) coupon is paid Monday 16 Dec 2024;
// 14 Dec 2025 (Sunday) maturity is paid Friday 12 Dec 2025.
func TestSEBIExampleDates(t *testing.T) {
	c := load(t)
	tests := []struct {
		due  string
		rule Rule
		want string
	}{
		{"2021-12-14", Following, "2021-12-14"},
		{"2022-12-14", Following, "2022-12-14"},
		{"2023-12-14", Following, "2023-12-14"},
		{"2024-12-14", Following, "2024-12-16"},
		{"2025-12-14", Preceding, "2025-12-12"},
	}
	for _, tc := range tests {
		got, covered, err := c.Adjust(d(t, tc.due), tc.rule)
		if err != nil {
			t.Fatal(err)
		}
		if got.String() != tc.want || !covered {
			t.Errorf("%s: got %v (covered %v), want %s", tc.due, got, covered, tc.want)
		}
	}
}

// Real run of holidays in the RBI Mumbai list: Fri 1 Nov 2024 (Diwali
// Amavasya), Sat 2 Nov 2024 (Bali Pratipada; a 1st Saturday, so only off
// because it is listed), Sun 3 Nov.
func TestConsecutiveHolidays(t *testing.T) {
	c := load(t)
	got, _, err := c.Adjust(d(t, "2024-11-01"), Following)
	if err != nil || got.String() != "2024-11-04" {
		t.Errorf("following 1 Nov 2024 = %v (%v), want 2024-11-04", got, err)
	}
	got, _, err = c.Adjust(d(t, "2024-11-03"), Preceding)
	if err != nil || got.String() != "2024-10-31" {
		t.Errorf("preceding 3 Nov 2024 = %v (%v), want 2024-10-31", got, err)
	}
}

func TestWeeklyOffs(t *testing.T) {
	c := load(t)
	for s, want := range map[string]bool{
		"2024-12-07": true,  // 1st Saturday
		"2024-12-14": false, // 2nd Saturday
		"2024-12-21": true,  // 3rd Saturday
		"2024-12-28": false, // 4th Saturday
		"2024-11-30": true,  // 5th Saturday
		"2024-12-15": false, // Sunday
		"2024-12-25": false, // Christmas (listed)
		"2024-12-24": true,  // Tuesday
	} {
		if got := c.IsWorkingDay(d(t, s)); got != want {
			t.Errorf("IsWorkingDay(%s) = %v, want %v", s, got, want)
		}
	}
}

// Outside 2020-2026 the holiday list is unknown: weekly offs still apply
// and the result is flagged as not covered.
func TestOutsideCoverage(t *testing.T) {
	c := load(t)
	got, covered, err := c.Adjust(d(t, "2030-01-05"), Following) // a Saturday, 1st of month
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != "2030-01-05" || covered {
		t.Errorf("got %v covered=%v, want 2030-01-05 covered=false", got, covered)
	}
	got, covered, _ = c.Adjust(d(t, "2026-12-31"), Following) // Thursday, covered
	if got.String() != "2026-12-31" || !covered {
		t.Errorf("got %v covered=%v, want 2026-12-31 covered=true", got, covered)
	}
}

func TestLoadRejects(t *testing.T) {
	good := `{"name":"X","source":"test","valid_from":"2024-01-01","valid_to":"2024-12-31",
	          "weekly_off":{"sunday":true,"saturdays_of_month":[2,4]},"holidays_csv":"h.csv"}`
	goodCSV := "date,name,kind\n2024-01-26,Republic Day,ni_act\n"
	tests := []struct {
		name, json, csv string
	}{
		{"unknown field", strings.Replace(good, `"name"`, `"nmae":"X","name"`, 1), goodCSV},
		{"missing valid_to", strings.Replace(good, `"valid_to":"2024-12-31",`, "", 1), goodCSV},
		{"missing source", strings.Replace(good, `"source":"test",`, "", 1), goodCSV},
		{"bad saturday", strings.Replace(good, "[2,4]", "[2,6]", 1), goodCSV},
		{"range reversed", strings.Replace(good, `"valid_to":"2024-12-31"`, `"valid_to":"2023-12-31"`, 1), goodCSV},
		{"bad header", good, "day,name,kind\n"},
		{"bad date", good, "date,name,kind\n2024-02-30,X,ni_act\n"},
		{"outside range", good, "date,name,kind\n2025-01-26,X,ni_act\n"},
		{"duplicate", good, goodCSV + "2024-01-26,Again,ni_act\n"},
		{"unknown kind", good, "date,name,kind\n2024-01-26,X,festival\n"},
	}
	for _, tc := range tests {
		dir := t.TempDir()
		js := filepath.Join(dir, "c.json")
		if err := os.WriteFile(js, []byte(tc.json), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "h.csv"), []byte(tc.csv), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(js); err == nil {
			t.Errorf("%s: Load succeeded, want an error", tc.name)
		}
	}
	// And the good pair loads.
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "c.json"), []byte(good), 0o644)
	os.WriteFile(filepath.Join(dir, "h.csv"), []byte(goodCSV), 0o644)
	if _, err := Load(filepath.Join(dir, "c.json")); err != nil {
		t.Errorf("good calendar rejected: %v", err)
	}
}
