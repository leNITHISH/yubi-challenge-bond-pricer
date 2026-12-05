package pricing_test

import (
	"encoding/csv"
	"math"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/curve"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
)

// Prices on a zero curve against QuantLib's DiscountingBondEngine
// (tools/gen_curve_vectors.py), settling on the curve date and 7 days later.
func TestCurveQuantLib(t *testing.T) {
	c, err := curve.Load("../../tests/vectors/curve-continuous.json")
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open("../../tests/vectors/curve_prices.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 7 {
		t.Fatalf("%d rows", len(rows))
	}
	dir := noHolidayDir(t)
	for _, r := range rows[1:] {
		freq, _ := strconv.Atoi(r[3])
		dc, err := daycount.Parse(r[5])
		if err != nil {
			t.Fatal(err)
		}
		b := bond.Bond{ID: r[0], Kind: bond.Fixed, Face: 100, CouponPct: num(t, r[4]), Freq: freq,
			Issue: d(t, r[1]), Maturity: d(t, r[2]), DayCount: dc, Calendar: "none",
			CouponRule: calendar.Following, MaturityRule: calendar.Preceding, MaturityInterest: bond.FullPeriod,
			CouponRounding: bond.RoundNone}
		in, err := engine.Build(b, dir)
		if err != nil {
			t.Fatal(err)
		}
		res, err := in.PriceCurve(d(t, r[6]), c)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(res.Clean-num(t, r[7])) > 1e-9 || math.Abs(res.Dirty-num(t, r[8])) > 1e-9 || math.Abs(res.Accrued-num(t, r[9])) > 1e-9 {
			t.Errorf("%s %s: clean %.12f dirty %.12f accrued %.12f; QuantLib %s %s %s", r[0], r[6], res.Clean, res.Dirty, res.Accrued, r[7], r[8], r[9])
		}
		// The implied yield reprices to the same clean price.
		back, err := in.Price(d(t, r[6]), res.Yield)
		if err != nil || math.Abs(back.Clean-res.Clean) > 1e-8 {
			t.Errorf("%s: implied yield %v reprices to %v (%v)", r[0], res.Yield, back.Clean, err)
		}
	}
}

func TestCurveExtrapolationWarnsAndDatesChecked(t *testing.T) {
	c, err := curve.Load("../../tests/vectors/curve-continuous.json")
	if err != nil {
		t.Fatal(err)
	}
	in := callable(t) // matures 2033, inside the 15-year curve
	res, err := in.PriceCurve(d(t, "2025-03-03"), c)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range res.Warnings {
		if strings.Contains(w, "extrapolated") {
			t.Errorf("unexpected warning %q", w)
		}
	}
	long := bond.Bond{ID: "long", Kind: bond.Fixed, Face: 100, CouponPct: 7, Freq: 2,
		Issue: d(t, "2025-01-01"), Maturity: d(t, "2055-01-01"), DayCount: daycount.ActActICMA, Calendar: "none",
		CouponRule: calendar.Following, MaturityRule: calendar.Preceding, MaturityInterest: bond.FullPeriod,
		CouponRounding: bond.RoundNone}
	lin, err := engine.Build(long, noHolidayDir(t))
	if err != nil {
		t.Fatal(err)
	}
	res, err = lin.PriceCurve(d(t, "2025-03-03"), c)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, w := range res.Warnings {
		found = found || strings.Contains(w, "extrapolated")
	}
	if !found {
		t.Error("30-year bond on a 15-year curve: no extrapolation warning")
	}
	if _, err := lin.PriceCurve(d(t, "2025-03-02"), c); err == nil {
		t.Error("settlement before the curve date accepted")
	}
}
