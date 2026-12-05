package pricing_test

import (
	"math"
	"testing"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
)

func universe(t testing.TB) map[string]*pricing.Instrument {
	dir := noHolidayDir(t)
	u := map[string]*pricing.Instrument{}
	for _, name := range []string{"sebi-ncs-example.json", "rbi-gsec-8.83-2023.json", "sebi-2016-semiannual.json",
		"sample-amortising.json", "sample-callable.json"} {
		u[name] = load(t, name)
	}
	u["30y-monthly-ICMA"] = benchBond(t, dir, 30, 12, daycount.ActActICMA)
	u["10y-semi-30E"] = benchBond(t, dir, 10, 2, daycount.Thirty360E)
	u["10y-annual-SEBI"] = benchBond(t, dir, 10, 1, daycount.ActActSEBI)
	stub := bond.Bond{ID: "stub", Kind: bond.Fixed, Face: 100, CouponPct: 9.1, Freq: 1,
		Issue: d(t, "2024-01-10"), Maturity: d(t, "2031-12-15"), FirstCoupon: d(t, "2024-12-15"), HasFirstCoupon: true,
		DayCount: daycount.ActActICMA, Calendar: "none", CouponRule: calendar.Following, MaturityRule: calendar.Preceding,
		MaturityInterest: bond.FullPeriod, CouponRounding: bond.RoundNone}
	zero := bond.Bond{ID: "zero", Kind: bond.Zero, Face: 100, Issue: d(t, "2024-01-01"), Maturity: d(t, "2031-06-30"),
		DayCount: daycount.Act365F, Calendar: "none", MaturityRule: calendar.Preceding, YieldFreq: 2}
	for _, b := range []bond.Bond{stub, zero} {
		in, err := engine.Build(b, dir)
		if err != nil {
			t.Fatal(err)
		}
		u[b.ID] = in
	}
	return u
}

// Invariant 9: the fast path equals the reference pricer within 1e-9 for
// price, accrued, first derivative and solved yield, on every bond in the
// universe at settlements every 23 days (street, money-market, ex-interest,
// stub, amortising and zero-coupon cases all occur).
func TestFastMatchesReference(t *testing.T) {
	checked := 0
	for name, in := range universe(t) {
		f, err := pricing.NewFast(in)
		if err != nil {
			t.Fatal(err)
		}
		step := date.Date(23)
		if len(in.Schedule.Periods) > 100 { // the reference is O(N^2): sample long monthly bonds more thinly
			step = 151
		}
		for s := in.Bond.Issue; s < in.Schedule.MaturityPay; s += step {
			for _, y := range []float64{-0.03, 0.02, 0.0812, 0.25} {
				ref, rerr := in.Risk(s, y, nil)
				q, ferr := f.Price(s, y)
				if (rerr == nil) != (ferr == nil) {
					t.Fatalf("%s %v: reference err %v, fast err %v", name, s, rerr, ferr)
				}
				if rerr != nil {
					continue
				}
				d1Ref := -ref.DV01 / 1e-4
				if math.Abs(q.Dirty-ref.Result.Dirty) > 1e-9 || math.Abs(q.Accrued-ref.Result.Accrued) > 1e-12 ||
					math.Abs(q.D1-d1Ref) > 1e-9*math.Max(1, math.Abs(d1Ref)) {
					t.Fatalf("%s %v y=%v: fast %.12f/%.12f d1 %.9f, reference %.12f/%.12f d1 %.9f",
						name, s, y, q.Dirty, q.Accrued, q.D1, ref.Result.Dirty, ref.Result.Accrued, d1Ref)
				}
				fy, err1 := f.Yield(s, ref.Result.Clean)
				ry, err2 := in.Yield(s, ref.Result.Clean)
				if err1 != nil || err2 != nil || math.Abs(fy.Yield-ry.Yield) > 1e-9 {
					t.Fatalf("%s %v: yield fast %v (%v) reference %v (%v)", name, s, fy.Yield, err1, ry.Yield, err2)
				}
				checked++
			}
		}
	}
	if checked < 3000 {
		t.Fatalf("only %d comparisons", checked)
	}
	t.Logf("%d fast/reference comparisons", checked)
}

// D15: no allocation per call.
func TestFastDoesNotAllocate(t *testing.T) {
	in := universe(t)["30y-monthly-ICMA"]
	f, err := pricing.NewFast(in)
	if err != nil {
		t.Fatal(err)
	}
	s := d(t, "2031-02-11")
	q, _ := f.Price(s, 0.0812)
	if n := testing.AllocsPerRun(100, func() { f.Price(s, 0.0812) }); n != 0 {
		t.Errorf("Price allocates %v times per call", n)
	}
	if n := testing.AllocsPerRun(100, func() { f.Yield(s, q.Clean) }); n != 0 {
		t.Errorf("Yield allocates %v times per call", n)
	}
}

func FuzzFastMatchesReference(f *testing.F) {
	f.Add(uint16(100), int16(812))
	f.Add(uint16(9000), int16(-250))
	in := benchBond(f, noHolidayDir(f), 30, 12, daycount.ActActICMA)
	fast, err := pricing.NewFast(in)
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, offset uint16, bp int16) {
		s := in.Bond.Issue + date.Date(offset)%(in.Bond.Maturity-in.Bond.Issue)
		y := float64(bp) / 10000
		if y <= -0.45 || y >= 0.95 {
			t.Skip()
		}
		ref, rerr := in.Price(s, y)
		q, ferr := fast.Price(s, y)
		if (rerr == nil) != (ferr == nil) {
			t.Fatalf("errors differ: %v / %v", rerr, ferr)
		}
		if rerr == nil && math.Abs(q.Dirty-ref.Dirty) > 1e-9 {
			t.Fatalf("%v y=%v: fast %v reference %v", s, y, q.Dirty, ref.Dirty)
		}
	})
}
