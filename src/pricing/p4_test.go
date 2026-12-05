package pricing_test

import (
	"encoding/csv"
	"math"
	"os"
	"strconv"
	"testing"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/cashflow"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
)

func p4Vectors(t *testing.T) [][]string {
	t.Helper()
	f, err := os.Open("../../tests/vectors/p4.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	return rows[1:]
}

func num(t *testing.T, s string) float64 {
	t.Helper()
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Same bond as tools/gen_p4_vectors.py: 9.25% half-yearly, ICMA, 10 lakh face,
// 25% repaid 15 Jan 2026, 25% 15 Jan 2027, 50% at maturity 15 Jan 2028.
func amortising(t *testing.T) *pricing.Instrument {
	t.Helper()
	b := bond.Bond{ID: "amort", Kind: bond.Fixed, Face: 1000000, CouponPct: 9.25, Freq: 2,
		Issue: d(t, "2024-01-15"), Maturity: d(t, "2028-01-15"), DayCount: daycount.ActActICMA, Calendar: "none",
		CouponRule: calendar.Following, MaturityRule: calendar.Preceding, MaturityInterest: bond.FullPeriod,
		CouponRounding: bond.RoundNone,
		Redemptions: []bond.Redemption{{Date: d(t, "2026-01-15"), Pct: 25}, {Date: d(t, "2027-01-15"), Pct: 25},
			{Date: d(t, "2028-01-15"), Pct: 50}}}
	in, err := engine.Build(b, noHolidayDir(t))
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// Same bond as tools/gen_p4_vectors.py: 8.5% annual ICMA, maturity 10 Jul
// 2033, callable 10 Jul 2028 at 101 and 10 Jul 2030 at 100.5.
func callable(t *testing.T) *pricing.Instrument {
	t.Helper()
	b := bond.Bond{ID: "call", Kind: bond.Fixed, Face: 100, CouponPct: 8.5, Freq: 1,
		Issue: d(t, "2023-07-10"), Maturity: d(t, "2033-07-10"), DayCount: daycount.ActActICMA, Calendar: "none",
		CouponRule: calendar.Following, MaturityRule: calendar.Preceding, MaturityInterest: bond.FullPeriod,
		CouponRounding: bond.RoundNone,
		Calls:          []bond.Call{{Date: d(t, "2028-07-10"), Price: 101}, {Date: d(t, "2030-07-10"), Price: 100.5}}}
	in, err := engine.Build(b, noHolidayDir(t))
	if err != nil {
		t.Fatal(err)
	}
	return in
}

// Invariant 6 plus hand calculation: coupons follow the outstanding principal,
// 10,00,000 x 9.25%/2 = 46,250, then 7,50,000 -> 34,687.5, then 5,00,000 -> 23,125.
func TestAmortisingCashFlows(t *testing.T) {
	in := amortising(t)
	var principal float64
	coupons := map[float64]int{}
	for _, f := range in.Flows {
		if f.Kind == cashflow.Principal {
			principal += f.Amount
		} else {
			coupons[f.Amount]++
		}
	}
	if math.Abs(principal-1000000) > 1e-6 {
		t.Errorf("principal repaid %v, want 1000000", principal)
	}
	if coupons[46250] != 4 || coupons[34687.5] != 2 || coupons[23125] != 2 {
		t.Errorf("coupon amounts %v", coupons)
	}
}

// Prices per 100 of outstanding face against QuantLib AmortizingFixedRateBond.
func TestAmortisingQuantLib(t *testing.T) {
	in := amortising(t)
	n := 0
	for _, r := range p4Vectors(t) {
		if r[0] != "amortising" {
			continue
		}
		n++
		settle, y, clean, accrued := d(t, r[1]), num(t, r[5]), num(t, r[6]), num(t, r[7])
		res, err := in.Price(settle, y)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(res.Clean-clean) > 1e-9 || math.Abs(res.Accrued-accrued) > 1e-9 {
			t.Errorf("%v y=%v: clean %.12f accrued %.12f; QuantLib %.12f %.12f", settle, y, res.Clean, res.Accrued, clean, accrued)
		}
		if r[8] == "true" {
			back, err := in.Yield(settle, clean)
			if err != nil || math.Abs(back.Yield-y) > 1e-9 {
				t.Errorf("%v: yield %.12f (%v), QuantLib %.12f", settle, back.Yield, err, y)
			}
		}
	}
	if n != 4 {
		t.Fatalf("%d amortising vectors, want 4", n)
	}
}

// Yield to maturity and to each call against QuantLib (a bond that matures
// on the call date at the call price). Where only one payment under a year
// away is left, our D21 money-market rule applies and QuantLib (always
// compounded) is not comparable; that case is a hand calculation:
// settle 20 Nov 2029, clean 101.8, accrued 8.5 x 133/365 = 3.0972602739726027,
// to the 2030 call: (109 / 104.8972602739726 - 1) / (232/365) = 0.0615339367534646.
func TestYieldToWorst(t *testing.T) {
	in := callable(t)
	type key struct{ settle, end string }
	want := map[key]float64{}
	cleanAt := map[string]float64{}
	for _, r := range p4Vectors(t) {
		if r[0] != "callable" {
			continue
		}
		want[key{r[1] + "/" + r[6], r[3]}] = num(t, r[5])
		cleanAt[r[1]+"/"+r[6]] = num(t, r[6])
	}
	worstEnd := map[string]string{
		"2025-03-03/103.25": "2028-07-10", // premium bond: the early call hurts most
		"2025-03-03/97.0":   "2033-07-10", // discount bond: maturity is worst
		"2029-11-20/101.8":  "2030-07-10",
	}
	for k, clean := range cleanAt {
		settle := d(t, k[:10])
		list, worst, err := in.YieldToWorst(settle, clean)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range list {
			if s.Result.MoneyMarket {
				if s.Date.String() != "2030-07-10" || math.Abs(s.Result.Yield-0.0615339367534646) > 1e-10 {
					t.Errorf("%s %v: money-market yield %.15f", k, s.Date, s.Result.Yield)
				}
				continue
			}
			w, ok := want[key{k, s.Date.String()}]
			if !ok || math.Abs(s.Result.Yield-w) > 1e-9 {
				t.Errorf("%s %s %v: yield %.12f, QuantLib %.12f", k, s.Label, s.Date, s.Result.Yield, w)
			}
		}
		if got := list[worst].Date.String(); got != worstEnd[k] {
			t.Errorf("%s: worst is %s, want %s", k, got, worstEnd[k])
		}
	}
}

// Price to worst and yield to worst are inverses: pricing to worst at y and
// solving yield to worst from that price gives back y.
func TestPriceToWorstInverse(t *testing.T) {
	in := callable(t)
	for _, settle := range []string{"2023-07-10", "2025-03-03", "2028-01-15", "2029-11-20"} {
		for _, y := range []float64{0.04, 0.085, 0.12} {
			s := d(t, settle)
			list, worst, err := in.PriceToWorst(s, y)
			if err != nil {
				t.Fatal(err)
			}
			for _, sc := range list {
				if sc.Result.Clean < list[worst].Result.Clean {
					t.Fatalf("%s: scenario %v cheaper than worst", settle, sc.Date)
				}
			}
			ylist, yworst, err := in.YieldToWorst(s, list[worst].Result.Clean)
			if err != nil {
				t.Fatal(err)
			}
			if math.Abs(ylist[yworst].Result.Yield-y) > 1e-8 {
				t.Errorf("%s y=%v: yield to worst came back %v", settle, y, ylist[yworst].Result.Yield)
			}
		}
	}
}

// A call whose date has passed, or whose record date is before settlement,
// is not a scenario.
func TestExpiredCallsIgnored(t *testing.T) {
	in := callable(t)
	list, _, err := in.YieldToWorst(d(t, "2028-07-01"), 100) // record_days is 0 here, so both calls still count
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Errorf("before first call: %d scenarios, want 3", len(list))
	}
	list, _, err = in.YieldToWorst(d(t, "2028-07-11"), 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("after first call: %d scenarios, want 2", len(list))
	}
}

func TestP4Rejects(t *testing.T) {
	cal := noHolidayDir(t)
	base := bond.Bond{ID: "x", Kind: bond.Fixed, Face: 100, CouponPct: 9, Freq: 2,
		Issue: d(t, "2024-01-15"), Maturity: d(t, "2028-01-15"), DayCount: daycount.ActActICMA, Calendar: "none",
		CouponRule: calendar.Following, MaturityRule: calendar.Preceding, MaturityInterest: bond.FullPeriod,
		CouponRounding: bond.RoundNone}
	offCycle := base
	offCycle.Redemptions = []bond.Redemption{{Date: d(t, "2026-03-01"), Pct: 50}, {Date: d(t, "2028-01-15"), Pct: 50}}
	if _, err := engine.Build(offCycle, cal); err == nil {
		t.Error("redemption off the coupon cycle accepted")
	}
	callOff := base
	callOff.Calls = []bond.Call{{Date: d(t, "2026-03-01"), Price: 100}}
	if _, err := engine.Build(callOff, cal); err == nil {
		t.Error("call off the coupon cycle accepted")
	}
}

// Review finding: a call days after settlement can need a yield outside the
// solver's range; that must not fail the valuation, and a yield below the
// range is the worst case. sample-callable.json: 8.5% annual ACT/ACT SEBI,
// call 2028-07-10 at 101, record date 15 days before. Settling 2028-06-25
// (the record date, still entitled to the call), 15 days before it.
func TestYieldToWorstOutsideSolverRange(t *testing.T) {
	in := load(t, "sample-callable.json")
	settle := d(t, "2028-06-25")

	// Hand calculation at clean 103.25 (solvable). Accrued: 351 days of a
	// 366-day coupon year (2027-07-10..2028-07-10 contains 29 Feb 2028):
	// 8.5 x 351/366. The call pays 8.5 + 101 = 109.5 per 100 in 15 days, one
	// payment under a year away, so simple interest on ACT/365:
	// y = (109.5 / dirty - 1) x 365/15.
	dirty := 103.25 + 8.5*351/366
	want := (109.5/dirty - 1) * 365 / 15 // about -41.54%
	list, worst, err := in.YieldToWorst(settle, 103.25)
	if err != nil {
		t.Fatal(err)
	}
	if got := list[worst]; got.Date != d(t, "2028-07-10") || math.Abs(got.Result.Yield-want) > 1e-9 {
		t.Errorf("worst %v yield %.10f, want 2028-07-10 at %.10f", got.Date, got.Result.Yield, want)
	}

	// At clean 104 the same formula gives (109.5/112.1516 - 1) x 365/15,
	// about -57.6%: below the -50% floor, so it cannot be solved. The other
	// scenarios must still come back and the call must be the worst.
	list, worst, err = in.YieldToWorst(settle, 104)
	if err != nil {
		t.Fatalf("valuation failed: %v", err)
	}
	if s := list[worst]; s.Date != d(t, "2028-07-10") || s.Err == nil || !s.BelowRange {
		t.Errorf("worst = %+v, want the 2028-07-10 call marked below range", s)
	}
	mat, err := in.Yield(settle, 104)
	if err != nil {
		t.Fatal(err)
	}
	if list[0].Label != "maturity" || list[0].Err != nil || list[0].Result.Yield != mat.Yield {
		t.Errorf("maturity scenario %+v, want yield %v", list[0], mat.Yield)
	}
}
