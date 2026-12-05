package pricing_test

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
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/money"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
)

const calendars = "../../data/calendars"

func d(t testing.TB, s string) date.Date {
	t.Helper()
	v, err := date.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// noHolidayDir writes a calendar named "none" where every day is a working day.
func noHolidayDir(t testing.TB) string {
	t.Helper()
	dir := t.TempDir()
	js := `{"name":"none","source":"test","valid_from":"1990-01-01","valid_to":"2100-12-31",
	        "weekly_off":{"sunday":false,"saturdays_of_month":[]},"holidays_csv":"none.csv"}`
	if err := os.WriteFile(filepath.Join(dir, "none.json"), []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "none.csv"), []byte("date,name,kind\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func load(t testing.TB, name string) *pricing.Instrument {
	t.Helper()
	in, err := engine.Load("../../data/bonds/"+name, calendars)
	if err != nil {
		t.Fatal(err)
	}
	return in
}

type vector struct {
	bond                         bond.Bond
	settle                       date.Date
	yield, clean, dirty, accrued float64
	solve                        bool // row came from a clean price
	id                           string
}

func vectors(t *testing.T) []vector {
	t.Helper()
	f, err := os.Open("../../tests/vectors/pricing.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	num := func(s string) float64 {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	var out []vector
	for _, r := range rows[1:] {
		freq, _ := strconv.Atoi(r[3])
		dc, err := daycount.Parse(r[7])
		if err != nil {
			t.Fatal(err)
		}
		b := bond.Bond{
			ID: r[0], Kind: bond.Fixed, Face: 100, CouponPct: num(r[6]), Freq: freq,
			Issue: d(t, r[1]), Maturity: d(t, r[2]), EOM: r[4] == "true", DayCount: dc, Calendar: "none",
			CouponRule: calendar.Following, MaturityRule: calendar.Preceding,
			MaturityInterest: bond.FullPeriod, CouponRounding: bond.RoundNone,
		}
		if r[5] != "" {
			b.FirstCoupon, b.HasFirstCoupon = d(t, r[5]), true
		}
		out = append(out, vector{b, d(t, r[8]), num(r[9]), num(r[10]), num(r[11]), num(r[12]), r[13] == "true", r[0]})
	}
	return out
}

// Price, accrued and yield against QuantLib 1.44 (tools/gen_pricing_vectors.py).
func TestQuantLibVectors(t *testing.T) {
	dir := noHolidayDir(t)
	vs := vectors(t)
	if len(vs) < 20 {
		t.Fatalf("only %d vectors", len(vs))
	}
	for _, v := range vs {
		in, err := engine.Build(v.bond, dir)
		if err != nil {
			t.Fatalf("%s: %v", v.id, err)
		}
		r, err := in.Price(v.settle, v.yield)
		if err != nil {
			t.Errorf("%s %v: %v", v.id, v.settle, err)
			continue
		}
		if math.Abs(r.Dirty-v.dirty) > 1e-9 || math.Abs(r.Accrued-v.accrued) > 1e-9 || math.Abs(r.Clean-v.clean) > 1e-9 {
			t.Errorf("%s %v y=%v: dirty %.12f accrued %.12f clean %.12f; QuantLib %.12f %.12f %.12f",
				v.id, v.settle, v.yield, r.Dirty, r.Accrued, r.Clean, v.dirty, v.accrued, v.clean)
		}
		if v.solve {
			ry, err := in.Yield(v.settle, v.clean)
			if err != nil || math.Abs(ry.Yield-v.yield) > 1e-9 {
				t.Errorf("%s %v clean %v: yield %.12f (%v), QuantLib %.12f", v.id, v.settle, v.clean, ry.Yield, err, v.yield)
			}
		}
	}
}

// PLAN §3 worked example (hand calculation): face 100, 8% half-yearly,
// 2 years, yield 10%, on a coupon date: 3.8095 + 3.6281 + 3.4554 + 85.5611
// = 96.4540; at 11% full repricing gives 94.7423.
func TestPlanWorkedExample(t *testing.T) {
	dir := noHolidayDir(t)
	b := bond.Bond{ID: "plan", Kind: bond.Fixed, Face: 100, CouponPct: 8, Freq: 2,
		Issue: d(t, "2024-01-15"), Maturity: d(t, "2026-01-15"), DayCount: daycount.Thirty360E, Calendar: "none",
		CouponRule: calendar.Following, MaturityRule: calendar.Preceding, MaturityInterest: bond.FullPeriod,
		CouponRounding: bond.RoundNone}
	in, err := engine.Build(b, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		y    float64
		want money.Per100E4
	}{{0.10, 964540}, {0.11, 947423}} {
		r, err := in.Price(b.Issue, tc.y)
		if err != nil {
			t.Fatal(err)
		}
		p, err := r.Publish()
		if err != nil {
			t.Fatal(err)
		}
		if p.Dirty != tc.want {
			t.Errorf("y=%v: dirty %d, want %d", tc.y, p.Dirty, tc.want)
		}
	}
	// Invariant 4: regular 30/360 bond on a coupon date at yield = coupon prices at 100.
	r, err := in.Price(b.Issue, 0.08)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(r.Dirty-100) > 1e-12 {
		t.Errorf("par bond priced %.15f", r.Dirty)
	}
}

// RBI G-Sec primer Q22, end to end from the data files: 8.83% GS 2023,
// settlement 30 Jan 2014, clean 100.50. Published: accrued 1.5943,
// dirty 102.0943, consideration on Rs 5 crore = Rs 5,10,47,150.
func TestRBIPrimerEndToEnd(t *testing.T) {
	in := load(t, "rbi-gsec-8.83-2023.json")
	r, err := in.Yield(d(t, "2014-01-30"), 100.50)
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Publish()
	if err != nil {
		t.Fatal(err)
	}
	if p.Accrued != 15943 || p.Clean != 1005000 || p.Dirty != 1020943 {
		t.Errorf("published clean %d accrued %d dirty %d", p.Clean, p.Accrued, p.Dirty)
	}
	paise, err := money.Consideration(5_00_00_000, p.Dirty)
	if err != nil || paise != 5_10_47_150_00 {
		t.Errorf("consideration %d paise (%v), want 5104715000", paise, err)
	}
	if len(r.Warnings) == 0 {
		t.Error("2014 dates are outside the calendar range; expected a warning")
	}
}

// D21 money-market case, hand calculation: SEBI example bond settled
// 16 Jun 2025 at 8%: only 89,500 + 10,00,000 due 14 Dec 2025 remain, 181 days.
// dirty = 108.95 / (1 + 0.08 x 181/365) = 104.79274270053757
// accrued = 8.95 x 184/365 = 4.511780821917808 (14 Dec 2024 to 16 Jun 2025)
func TestMoneyMarketLastPeriod(t *testing.T) {
	in := load(t, "sebi-ncs-example.json")
	r, err := in.Price(d(t, "2025-06-16"), 0.08)
	if err != nil {
		t.Fatal(err)
	}
	if !r.MoneyMarket {
		t.Error("expected the money-market formula")
	}
	if math.Abs(r.Dirty-104.79274270053757) > 1e-11 || math.Abs(r.Accrued-4.511780821917808) > 1e-12 {
		t.Errorf("dirty %.14f accrued %.15f", r.Dirty, r.Accrued)
	}
	back, err := in.Yield(d(t, "2025-06-16"), r.Clean)
	if err != nil || math.Abs(back.Yield-0.08) > 1e-10 {
		t.Errorf("yield back %v (%v)", back.Yield, err)
	}
}

// O4 (provisional): settling 5 Dec 2024 is after the 29 Nov record date of
// the 14 Dec 2024 coupon, so the buyer does not get it. Hand calculation:
// accrued = -8.95 x 9/366 = -0.22008196721311477.
func TestExInterest(t *testing.T) {
	in := load(t, "sebi-ncs-example.json")
	r, err := in.Price(d(t, "2024-12-05"), 0.08)
	if err != nil {
		t.Fatal(err)
	}
	if !r.ExInterest || r.Rows[0].Flow.Due.String() != "2025-12-14" {
		t.Errorf("ex-interest %v, first row due %v", r.ExInterest, r.Rows[0].Flow.Due)
	}
	if math.Abs(r.Accrued-(-0.22008196721311477)) > 1e-15 {
		t.Errorf("accrued %.17f", r.Accrued)
	}
	// A day before the record date the buyer still gets the coupon.
	r, err = in.Price(d(t, "2024-11-29"), 0.08)
	if err != nil || r.ExInterest || r.Rows[0].Flow.Due.String() != "2024-12-14" {
		t.Errorf("on record date: ex %v first due %v (%v)", r.ExInterest, r.Rows[0].Flow.Due, err)
	}
}

// Invariant 2: price strictly falls as yield rises.
func TestPriceFallsAsYieldRises(t *testing.T) {
	for _, name := range []string{"sebi-ncs-example.json", "rbi-gsec-8.83-2023.json"} {
		in := load(t, name)
		settle := in.Bond.Issue + 100
		prev := math.Inf(1)
		for y := -0.40; y < 0.95; y += 0.005 {
			r, err := in.Price(settle, y)
			if err != nil {
				t.Fatal(err)
			}
			if r.Dirty >= prev {
				t.Fatalf("%s: price %v at y=%v not below %v", name, r.Dirty, y, prev)
			}
			prev = r.Dirty
		}
	}
}

// Invariants 1 and 3: price -> yield -> price round trip, dirty = clean + accrued.
func TestRoundTrip(t *testing.T) {
	for _, name := range []string{"sebi-ncs-example.json", "rbi-gsec-8.83-2023.json", "sebi-2016-semiannual.json"} {
		in := load(t, name)
		lastRecord := in.Flows[len(in.Flows)-1].Record // after this the bond cannot be bought for redemption
		for s := in.Bond.Issue; s <= lastRecord; s += 37 {
			for _, y := range []float64{-0.02, 0.0001, 0.05, 0.0895, 0.15, 0.40} {
				r, err := in.Price(s, y)
				if err != nil {
					t.Fatalf("%s %v: %v", name, s, err)
				}
				if math.Abs(r.Dirty-(r.Clean+r.Accrued)) > 1e-12 {
					t.Fatalf("%s %v: dirty != clean + accrued", name, s)
				}
				back, err := in.Yield(s, r.Clean)
				if err != nil {
					t.Fatalf("%s %v y=%v: %v", name, s, y, err)
				}
				if math.Abs(back.Yield-y) > 1e-8 {
					t.Fatalf("%s %v: yield %v came back as %v", name, s, y, back.Yield)
				}
			}
		}
	}
}

// Invariant 12: bad input is an error, never NaN or a silent default.
func TestErrors(t *testing.T) {
	in := load(t, "sebi-ncs-example.json")
	cases := []struct {
		name string
		run  func() error
	}{
		{"settle before issue", func() error { _, err := in.Price(d(t, "2020-12-13"), 0.08); return err }},
		{"settle on redemption", func() error { _, err := in.Price(d(t, "2025-12-12"), 0.08); return err }},
		{"after redemption record date", func() error { _, err := in.Price(d(t, "2025-12-01"), 0.08); return err }},
		{"NaN yield", func() error { _, err := in.Price(d(t, "2023-01-02"), math.NaN()); return err }},
		{"yield -60%", func() error { _, err := in.Price(d(t, "2023-01-02"), -0.6); return err }},
		{"zero price", func() error { _, err := in.Yield(d(t, "2023-01-02"), 0); return err }},
		{"unreachable price", func() error { _, err := in.Yield(d(t, "2023-01-02"), 1000); return err }},
	}
	for _, c := range cases {
		if err := c.run(); err == nil {
			t.Errorf("%s: no error", c.name)
		}
	}
}

// Fuzzed round trip on the stub bond from the vector file.
func FuzzRoundTrip(f *testing.F) {
	f.Add(uint16(10), int16(725))
	f.Add(uint16(1500), int16(-300))
	f.Add(uint16(2000), int16(4000))
	dir := noHolidayDir(f)
	b := bond.Bond{ID: "fuzz", Kind: bond.Fixed, Face: 100, CouponPct: 7.25, Freq: 2,
		Issue: d(f, "2024-03-10"), Maturity: d(f, "2030-06-15"), DayCount: daycount.ActActICMA, Calendar: "none",
		CouponRule: calendar.Following, MaturityRule: calendar.Preceding, MaturityInterest: bond.FullPeriod,
		CouponRounding: bond.RoundNone}
	in, err := engine.Build(b, dir)
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, offset uint16, bp int16) {
		settle := b.Issue + date.Date(offset)%(b.Maturity-b.Issue)
		y := float64(bp) / 10000
		if y <= -0.45 || y >= 0.95 {
			t.Skip()
		}
		r, err := in.Price(settle, y)
		if err != nil {
			t.Fatal(err)
		}
		back, err := in.Yield(settle, r.Clean)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(back.Yield-y) > 1e-8 {
			t.Fatalf("settle %v: %v -> %v", settle, y, back.Yield)
		}
	})
}

// PLAN edge case "one day to maturity", hand calculation. 8.83% GS 2023
// matures Sat 25 Nov 2023 (4th Saturday), paid Fri 24 Nov; record date is
// 1 day before the due date (24 Nov). Settling Thu 23 Nov is the last day
// the bond can be bought: one payment (100 + 4.415) is left, under a year
// away, so the money-market formula applies on 30E/360 days (2/360):
//
//	accrued = 8.83 x 178/360 = 4.365944444444445 (25 May -> 23 Nov, 30E/360)
//	dirty   = 104.415 / (1 + 0.07 x 2/360) = 104.37440995168545
//
// Settling on the payment day itself is an error: the bond has been redeemed.
func TestOneDayToMaturity(t *testing.T) {
	in := load(t, "rbi-gsec-8.83-2023.json")
	r, err := in.Price(d(t, "2023-11-23"), 0.07)
	if err != nil {
		t.Fatal(err)
	}
	if !r.MoneyMarket || math.Abs(r.Accrued-4.365944444444445) > 1e-12 || math.Abs(r.Dirty-104.37440995168545) > 1e-11 {
		t.Errorf("mm %v accrued %.15f dirty %.14f", r.MoneyMarket, r.Accrued, r.Dirty)
	}
	back, err := in.Yield(d(t, "2023-11-23"), r.Clean)
	if err != nil || math.Abs(back.Yield-0.07) > 1e-9 {
		t.Errorf("yield back %v (%v)", back.Yield, err)
	}
	if _, err := in.Price(d(t, "2023-11-24"), 0.07); err == nil {
		t.Error("settlement on the redemption payment day accepted")
	}
}
