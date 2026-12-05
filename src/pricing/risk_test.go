package pricing_test

import (
	"encoding/csv"
	"math"
	"os"
	"testing"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
)

// PLAN §3 (hand calculation): face 100, 8% half-yearly, 2 years, 10%, on a
// coupon date. Macaulay 1.8852, modified 1.7955, DV01 0.01732 per 100.
// At 11%: duration alone predicts 94.7223, full repricing gives 94.7423.
func TestPlanRiskExample(t *testing.T) {
	b := bond.Bond{ID: "plan", Kind: bond.Fixed, Face: 100, CouponPct: 8, Freq: 2,
		Issue: d(t, "2024-01-15"), Maturity: d(t, "2026-01-15"), DayCount: daycount.Thirty360E, Calendar: "none",
		CouponRule: calendar.Following, MaturityRule: calendar.Preceding, MaturityInterest: bond.FullPeriod,
		CouponRounding: bond.RoundNone}
	in, err := engine.Build(b, noHolidayDir(t))
	if err != nil {
		t.Fatal(err)
	}
	rk, err := in.Risk(b.Issue, 0.10, []float64{100})
	if err != nil {
		t.Fatal(err)
	}
	round := func(x float64, dp int) float64 { s := math.Pow(10, float64(dp)); return math.Round(x*s) / s }
	if round(rk.Macaulay, 4) != 1.8852 || round(rk.Modified, 4) != 1.7955 || round(rk.DV01, 5) != 0.01732 {
		t.Errorf("Macaulay %v modified %v DV01 %v", rk.Macaulay, rk.Modified, rk.DV01)
	}
	sh := rk.Shocks[0]
	if round(sh.DurationEst, 4) != 94.7223 || round(sh.Full, 4) != 94.7423 {
		t.Errorf("+100bp: duration estimate %v, full %v", sh.DurationEst, sh.Full)
	}
	// Adding convexity must close most of the gap.
	if math.Abs(sh.DurConvEst-sh.Full) >= math.Abs(sh.DurationEst-sh.Full)/10 {
		t.Errorf("convexity estimate %v not much closer to %v than %v", sh.DurConvEst, sh.Full, sh.DurationEst)
	}
}

// Macaulay, modified duration and convexity against QuantLib 1.44
// (columns 14-16 of tests/vectors/pricing.csv).
func TestRiskQuantLib(t *testing.T) {
	f, err := os.Open("../../tests/vectors/pricing.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	dir := noHolidayDir(t)
	vs := vectors(t)
	for i, v := range vs {
		in, err := engine.Build(v.bond, dir)
		if err != nil {
			t.Fatal(err)
		}
		rk, err := in.Risk(v.settle, v.yield, nil)
		if err != nil {
			t.Fatalf("%s %v: %v", v.id, v.settle, err)
		}
		r := rows[i+1]
		mac, mod, cvx := num(t, r[14]), num(t, r[15]), num(t, r[16])
		if math.Abs(rk.Macaulay-mac) > 1e-9 || math.Abs(rk.Modified-mod) > 1e-9 || math.Abs(rk.Convexity-cvx) > 1e-7 {
			t.Errorf("%s %v: mac %.12f mod %.12f cvx %.10f; QuantLib %.12f %.12f %.10f",
				v.id, v.settle, rk.Macaulay, rk.Modified, rk.Convexity, mac, mod, cvx)
		}
	}
}

// Invariant 10: analytic DV01 and convexity match bump-and-reprice (central
// differences), on the street formula, the money-market formula, an
// amortising bond and a zero-coupon bond.
func TestRiskMatchesBumpAndReprice(t *testing.T) {
	zero := bond.Bond{ID: "zero", Kind: bond.Zero, Face: 100, Issue: d(t, "2024-01-01"), Maturity: d(t, "2031-06-30"),
		DayCount: daycount.Act365F, Calendar: "none", MaturityRule: calendar.Preceding, YieldFreq: 2}
	zin, err := engine.Build(zero, noHolidayDir(t))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		in     *pricing.Instrument
		settle date.Date
		mm     bool
	}{
		{"street SEBI", load(t, "sebi-ncs-example.json"), d(t, "2022-03-17"), false},
		{"money market SEBI", load(t, "sebi-ncs-example.json"), d(t, "2025-06-16"), true},
		{"G-Sec 30E/360", load(t, "rbi-gsec-8.83-2023.json"), d(t, "2014-01-30"), false},
		{"amortising", amortising(t), d(t, "2026-03-01"), false},
		{"zero coupon", zin, d(t, "2024-08-19"), false},
	}
	const h = 1e-5
	for _, c := range cases {
		for _, y := range []float64{0.01, 0.0825, 0.2} {
			rk, err := c.in.Risk(c.settle, y, nil)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if rk.Result.MoneyMarket != c.mm {
				t.Fatalf("%s: money market %v", c.name, rk.Result.MoneyMarket)
			}
			up, err1 := c.in.Price(c.settle, y+h)
			dn, err2 := c.in.Price(c.settle, y-h)
			if err1 != nil || err2 != nil {
				t.Fatal(err1, err2)
			}
			p := rk.Result.Dirty
			bumpDV01 := (dn.Dirty - up.Dirty) / (2 * h) * 1e-4
			bumpCvx := (up.Dirty + dn.Dirty - 2*p) / (h * h) / p
			if math.Abs(rk.DV01-bumpDV01) > 1e-9 {
				t.Errorf("%s y=%v: DV01 %.12f, bump %.12f", c.name, y, rk.DV01, bumpDV01)
			}
			if math.Abs(rk.Convexity-bumpCvx) > 1e-3*math.Max(1, rk.Convexity) {
				t.Errorf("%s y=%v: convexity %.8f, bump %.8f", c.name, y, rk.Convexity, bumpCvx)
			}
		}
	}
}

// Shocks that push the yield out of range are errors, not NaN.
// A shift that would leave the solver's range is listed as skipped; the
// other shifts and the base figures still come back (review finding: one
// out-of-range default shock used to fail the whole valuation).
func TestShockOutOfRange(t *testing.T) {
	in := load(t, "sebi-ncs-example.json")
	settle := d(t, "2022-03-17")
	rk, err := in.Risk(settle, 0.02, []float64{-6000, 100}) // 2% - 60% = -58%, below the -50% floor
	if err != nil {
		t.Fatal(err)
	}
	if len(rk.SkippedBp) != 1 || rk.SkippedBp[0] != -6000 {
		t.Errorf("skipped %v, want [-6000]", rk.SkippedBp)
	}
	if len(rk.Shocks) != 1 || rk.Shocks[0].ShiftBp != 100 {
		t.Errorf("shocks %+v, want only +100", rk.Shocks)
	}
	base, err := in.Risk(settle, 0.02, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rk.Modified != base.Modified || rk.DV01 != base.DV01 {
		t.Errorf("base figures changed by a skipped shock")
	}
}
