package schedule

import (
	"encoding/csv"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
)

func d(t *testing.T, s string) date.Date {
	t.Helper()
	v, err := date.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// noHolidays is a calendar where every day is a working day, so tests of
// the coupon cycle are not mixed up with holiday adjustment.
func noHolidays(t *testing.T) *calendar.Calendar {
	t.Helper()
	dir := t.TempDir()
	js := `{"name":"NONE","source":"test","valid_from":"1990-01-01","valid_to":"2100-12-31",
	        "weekly_off":{"sunday":false,"saturdays_of_month":[]},"holidays_csv":"h.csv"}`
	if err := os.WriteFile(filepath.Join(dir, "c.json"), []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "h.csv"), []byte("date,name,kind\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := calendar.Load(filepath.Join(dir, "c.json"))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Coupon dates and ACT/ACT ICMA fractions, including short, long and
// end-of-month stubs, against QuantLib 1.44 (tools/gen_schedule_vectors.py).
func TestQuantLibSchedules(t *testing.T) {
	f, err := os.Open("../../tests/vectors/schedule.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	cal := noHolidays(t)
	type want struct {
		start, end string
		yf         float64
	}
	cases := map[string][]want{}
	bonds := map[string]bond.Bond{}
	var order []string
	for _, r := range rows[1:] {
		id := r[0]
		if _, seen := bonds[id]; !seen {
			freq, _ := strconv.Atoi(r[3])
			b := bond.Bond{
				ID: id, Kind: bond.Fixed, Face: 100, CouponPct: 5, Freq: freq,
				Issue: d(t, r[1]), Maturity: d(t, r[2]), EOM: r[4] == "true",
				DayCount: daycount.ActActICMA, CouponRule: calendar.Following, MaturityRule: calendar.Preceding,
			}
			if r[5] != "" {
				b.FirstCoupon, b.HasFirstCoupon = d(t, r[5]), true
			}
			bonds[id] = b
			order = append(order, id)
		}
		yf, _ := strconv.ParseFloat(r[9], 64)
		cases[id] = append(cases[id], want{r[7], r[8], yf})
	}
	if len(order) < 10 {
		t.Fatalf("only %d cases in vector file", len(order))
	}
	for _, id := range order {
		s, err := Build(bonds[id], cal)
		if err != nil {
			t.Errorf("%s: %v", id, err)
			continue
		}
		ws := cases[id]
		if len(s.Periods) != len(ws) {
			t.Errorf("%s: %d periods, QuantLib %d", id, len(s.Periods), len(ws))
			continue
		}
		for i, w := range ws {
			p := s.Periods[i]
			if p.Start.String() != w.start || p.End.String() != w.end {
				t.Errorf("%s period %d: %v..%v, QuantLib %s..%s", id, i, p.Start, p.End, w.start, w.end)
				continue
			}
			yf, err := p.Fraction(daycount.ActActICMA, p.Start, p.End, s.Anchor)
			if err != nil || math.Abs(yf-w.yf) > 1e-15 {
				t.Errorf("%s period %d: ICMA fraction %.17g (%v), QuantLib %.17g", id, i, yf, err, w.yf)
			}
		}
	}
}

// Invariant 7: schedule dates strictly increase and every payment date is
// a working day. SEBI master-circular bond on the real Mumbai calendar.
func TestDatesIncreaseAndPayOnWorkingDays(t *testing.T) {
	cal, err := calendar.Load("../../data/calendars/in-mumbai.json")
	if err != nil {
		t.Fatal(err)
	}
	b, err := bond.Load("../../data/bonds/sebi-ncs-example.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := Build(b, cal)
	if err != nil {
		t.Fatal(err)
	}
	prev := b.Issue
	for i, p := range s.Periods {
		if p.Start != prev || p.End <= p.Start {
			t.Errorf("period %d: %v..%v does not follow %v", i, p.Start, p.End, prev)
		}
		if !cal.IsWorkingDay(p.Pay) {
			t.Errorf("period %d: pays on non-working day %v", i, p.Pay)
		}
		prev = p.End
	}
	if prev != b.Maturity {
		t.Errorf("last period ends %v, maturity %v", prev, b.Maturity)
	}
}

func TestEOMFlagMustMatchAnchor(t *testing.T) {
	b := bond.Bond{Kind: bond.Fixed, Freq: 2, Issue: d(t, "2024-01-01"), Maturity: d(t, "2027-06-15"),
		EOM: true, DayCount: daycount.ActActICMA, CouponRule: calendar.Following, MaturityRule: calendar.Preceding}
	if _, err := Build(b, noHolidays(t)); err == nil {
		t.Error("eom true with mid-month maturity accepted")
	}
}
