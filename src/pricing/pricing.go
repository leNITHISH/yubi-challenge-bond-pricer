// Package pricing is the reference pricer (decision D13): price from yield,
// yield from price, accrued interest, and the per-cash-flow rows that the
// explain feature prints. It favours clarity over speed; a faster path must
// match it.
//
// Street convention (D10): dirty = sum CF / (1 + y/f)^n, where n counts
// coupon periods from settlement to each scheduled (unadjusted) due date
// (SEBI RFQ rule, May 2025). A partial period counts as DSC/E: days to the
// next coupon over days in the coupon period, measured with the bond's own
// day count. For 30/360 bonds E is 360/f, as in Excel's YIELD with basis 4,
// which the RBI primer (Box III) names for G-Secs.
//
// Money-market convention (D21): when only the final payment remains and it
// is less than a year away, dirty = CF / (1 + y x t), with t on ACT/365
// (FIMMDA 6.9.1(c)) or, for 30/360 bonds, days/360 (Excel YIELD's last-period
// formula).
package pricing

import (
	"errors"
	"fmt"
	"math"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/cashflow"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/money"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/schedule"
)

// Instrument is a bond with its schedule and cash flows built.
type Instrument struct {
	Bond     bond.Bond
	Schedule schedule.Schedule
	Flows    []cashflow.Flow
}

// Row is one cash flow the buyer receives, with its discounting.
type Row struct {
	Flow    cashflow.Flow
	Periods float64 // discount exponent: coupon periods (street) or years (money market)
	DF      float64 // discount factor
	PV      float64 // present value per 100 face
}

// Result is a full valuation at one settlement date and yield.
type Result struct {
	Settlement  date.Date
	Yield       float64 // decimal, e.g. 0.0895
	Dirty       float64 // per 100 face
	Accrued     float64 // per 100 face; negative when ex-interest
	Clean       float64 // per 100 face
	ExInterest  bool    // settlement after the next coupon's record date: seller keeps it
	MoneyMarket bool    // valued with the simple-interest formula (D21)
	Rows        []Row
	Warnings    []string
	Iterations  int    // yield solver iterations (0 when the yield was given)
	Curve       string // name of the zero curve used, if valued on a curve
}

// Yield solver settings (D11).
const (
	yieldLo, yieldHi = -0.5, 1.0 // bracket: -50% to 100%
	priceTol         = 1e-10     // per 100 face
	maxIter          = 100
)

// setup is everything about a valuation that does not depend on the yield.
type setup struct {
	settle      date.Date
	scale       float64 // 100 / principal the buyer will receive: prices are per 100 of outstanding face
	accrued     float64 // per 100
	exInterest  bool
	moneyMarket bool
	freq        float64 // compounding periods per year (street)
	rows        []Row   // Flow and Periods filled
	warnings    []string
}

func (in *Instrument) prepare(settle date.Date) (setup, error) {
	b := in.Bond
	st := setup{settle: settle}
	if settle < b.Issue {
		return st, fmt.Errorf("pricing: settlement %v is before issue date %v", settle, b.Issue)
	}
	if settle >= in.Schedule.MaturityPay || settle >= b.Maturity {
		return st, fmt.Errorf("pricing: settlement %v is on or after redemption (%v)", settle, in.Schedule.MaturityPay)
	}
	// Flows still owed after settlement, by scheduled due date.
	var owed []cashflow.Flow
	for _, f := range in.Flows {
		if f.Due > settle {
			owed = append(owed, f)
		}
	}
	// Ex-interest (O4): everything due on the next date goes to whoever held
	// on its record date.
	if len(owed) > 0 && settle > owed[0].Record {
		if owed[0].Due == b.Maturity {
			return st, fmt.Errorf("pricing: settlement %v is after the redemption record date %v", settle, owed[0].Record)
		}
		st.exInterest = true
		next := owed[0].Due
		for len(owed) > 0 && owed[0].Due == next {
			owed = owed[1:]
		}
	}
	// Prices are per 100 of the face value the buyer holds: the principal
	// outstanding when the first owed payment accrues.
	if len(owed) == 0 || owed[0].Outstanding <= 0 {
		return st, fmt.Errorf("pricing: no principal outstanding after %v", settle)
	}
	st.scale = 100 / owed[0].Outstanding

	// Accrued interest in the coupon period containing settlement.
	if b.Kind == bond.Fixed {
		var p schedule.Period
		found := false
		for _, q := range in.Schedule.Periods {
			if q.Start <= settle && settle < q.End {
				p, found = q, true
				break
			}
		}
		if !found {
			return st, fmt.Errorf("pricing: no coupon period contains %v", settle)
		}
		rate := b.CouponPct / 100
		outstanding := float64(b.Face)
		for _, f := range in.Flows {
			if f.Kind == cashflow.Coupon && f.Due == p.End {
				outstanding = f.Outstanding
			}
		}
		if st.exInterest {
			yf, err := p.Fraction(b.DayCount, settle, p.End, in.Schedule.Anchor)
			if err != nil {
				return st, err
			}
			st.accrued = -outstanding * rate * yf * st.scale
		} else {
			yf, err := p.Fraction(b.DayCount, p.Start, settle, in.Schedule.Anchor)
			if err != nil {
				return st, err
			}
			st.accrued = outstanding * rate * yf * st.scale
		}
	}

	// Discount exponents.
	last := owed[len(owed)-1].Due
	oneYear, err := settle.AddMonths(12)
	if err != nil {
		return st, err
	}
	st.moneyMarket = owed[0].Due == last && last < oneYear
	switch {
	case st.moneyMarket:
		t, err := moneyMarketYears(b.DayCount, settle, last)
		if err != nil {
			return st, err
		}
		for _, f := range owed {
			st.rows = append(st.rows, Row{Flow: f, Periods: t})
		}
	case b.Kind == bond.Zero:
		if b.DayCount == daycount.ActActICMA || b.DayCount == daycount.ActActSEBI {
			return st, fmt.Errorf("pricing: zero-coupon bond needs a day count without coupon periods, got %v", b.DayCount)
		}
		yf, err := b.DayCount.YearFraction(settle, last, daycount.Ref{})
		if err != nil {
			return st, err
		}
		st.freq = float64(b.YieldFreq)
		st.rows = append(st.rows, Row{Flow: owed[0], Periods: yf * st.freq})
	default:
		st.freq = float64(b.Freq)
		for _, f := range owed {
			n, err := in.periods(settle, f.Due)
			if err != nil {
				return st, err
			}
			st.rows = append(st.rows, Row{Flow: f, Periods: n})
		}
	}
	for _, r := range st.rows {
		if !r.Flow.Covered {
			st.warnings = append(st.warnings, fmt.Sprintf("payment date %v decided without a holiday list (outside calendar range)", r.Flow.Pay))
			break
		}
	}
	return st, nil
}

func is30360(c daycount.Convention) bool {
	return c == daycount.Thirty360E || c == daycount.Thirty360US
}

func moneyMarketYears(c daycount.Convention, a, b date.Date) (float64, error) {
	if is30360(c) {
		days, err := c.Days(a, b)
		return float64(days) / 360, err
	}
	return float64(b-a) / 365, nil
}

// periods counts coupon periods from a to b along the schedule's notional
// cycle: each piece is days / days-in-its-coupon-period (DSC/E).
func (in *Instrument) periods(a, b date.Date) (float64, error) {
	c := in.Bond.DayCount
	var n float64
	for _, p := range in.Schedule.Periods {
		for _, r := range p.Notional {
			lo := max(a, p.Start, r.Start)
			hi := min(b, p.End, r.End)
			if hi <= lo {
				continue
			}
			if is30360(c) {
				days, err := c.Days(lo, hi)
				if err != nil {
					return 0, err
				}
				n += float64(days) / (360 / float64(in.Bond.Freq))
			} else {
				n += float64(hi-lo) / float64(r.End-r.Start)
			}
		}
	}
	return n, nil
}

// dirty returns the dirty price per 100 and its first and second
// derivatives with respect to y. Risk measures all come from these.
func (st *setup) dirty(y float64) (price, d1, d2 float64) {
	for _, r := range st.rows {
		cf := r.Flow.Amount * st.scale
		if st.moneyMarket {
			// P = cf/(1+yt);  P' = -cf t/(1+yt)^2;  P'' = 2 cf t^2/(1+yt)^3
			t := r.Periods
			den := 1 + y*t
			price += cf / den
			d1 -= cf * t / (den * den)
			d2 += 2 * cf * t * t / (den * den * den)
		} else {
			// P = cf b^-n with b = 1+y/f;  P' = -cf (n/f) b^-(n+1);  P'' = cf (n/f)((n+1)/f) b^-(n+2)
			n, f := r.Periods, st.freq
			base := 1 + y/f
			v := math.Pow(base, -n)
			price += cf * v
			d1 -= cf * n / f * v / base
			d2 += cf * n / f * (n + 1) / f * v / (base * base)
		}
	}
	return price, d1, d2
}

func (st *setup) result(y float64) Result {
	res := Result{
		Settlement: st.settle, Yield: y, Accrued: st.accrued,
		ExInterest: st.exInterest, MoneyMarket: st.moneyMarket, Warnings: st.warnings,
	}
	for _, r := range st.rows {
		if st.moneyMarket {
			r.DF = 1 / (1 + y*r.Periods)
		} else {
			r.DF = math.Pow(1+y/st.freq, -r.Periods)
		}
		r.PV = r.Flow.Amount * st.scale * r.DF
		res.Dirty += r.PV
		res.Rows = append(res.Rows, r)
	}
	res.Clean = res.Dirty - res.Accrued
	return res
}

func checkYield(y float64) error {
	if math.IsNaN(y) || math.IsInf(y, 0) || y <= yieldLo || y >= yieldHi {
		return fmt.Errorf("pricing: yield %v outside (%v, %v)", y, yieldLo, yieldHi)
	}
	return nil
}

// Price values the bond at settlement for yield y (decimal).
func (in *Instrument) Price(settle date.Date, y float64) (Result, error) {
	if err := checkYield(y); err != nil {
		return Result{}, err
	}
	st, err := in.prepare(settle)
	if err != nil {
		return Result{}, err
	}
	return st.result(y), nil
}

// Yield finds the yield that gives clean price per 100 at settlement:
// Newton's method, falling back to bisection whenever a step leaves the
// current bracket (D11).
func (in *Instrument) Yield(settle date.Date, clean float64) (Result, error) {
	if math.IsNaN(clean) || math.IsInf(clean, 0) || clean <= 0 {
		return Result{}, fmt.Errorf("pricing: clean price must be a positive number, got %v", clean)
	}
	st, err := in.prepare(settle)
	if err != nil {
		return Result{}, err
	}
	target := clean + st.accrued
	b := in.Bond
	lo, hi := yieldLo+1e-9, yieldHi-1e-9
	pLo, _, _ := st.dirty(lo)
	pHi, _, _ := st.dirty(hi)
	if target > pLo || target < pHi {
		return Result{}, fmt.Errorf("pricing: no yield in (%v%%, %v%%) gives clean price %v (reachable clean range %.4f..%.4f)",
			yieldLo*100, yieldHi*100, clean, pHi-st.accrued, pLo-st.accrued)
	}
	y := b.CouponPct / 100
	if y <= lo || y >= hi {
		y = 0.05
	}
	for i := 1; i <= maxIter; i++ {
		p, dp, _ := st.dirty(y)
		diff := p - target
		if math.Abs(diff) < priceTol {
			res := st.result(y)
			res.Iterations = i
			return res, nil
		}
		if diff > 0 { // price too high: yield must rise
			lo = y
		} else {
			hi = y
		}
		next := y - diff/dp
		if dp == 0 || math.IsNaN(next) || next <= lo || next >= hi {
			next = (lo + hi) / 2
		}
		y = next
	}
	return Result{}, errors.New("pricing: yield solver did not converge in 100 iterations")
}

// Published holds the figures rounded to four decimals for display (D22).
type Published struct {
	Dirty    money.Per100E4 `json:"dirty"`
	Accrued  money.Per100E4 `json:"accrued"`
	Clean    money.Per100E4 `json:"clean"`
	YieldPct money.Per100E4 `json:"yield_pct"`
}

// Publish rounds a result to four decimals. Clean and accrued are rounded
// and the published dirty price is their sum, as in the RBI primer
// (100.50 + 1.5943 = 102.0943), so dirty = clean + accrued holds exactly.
func (r Result) Publish() (Published, error) {
	var p Published
	var err error
	if p.Accrued, err = money.RoundPer100(r.Accrued); err != nil {
		return p, err
	}
	if p.Clean, err = money.RoundPer100(r.Clean); err != nil {
		return p, err
	}
	p.Dirty = p.Clean + p.Accrued
	p.YieldPct, err = money.RoundPer100(r.Yield * 100)
	return p, err
}
