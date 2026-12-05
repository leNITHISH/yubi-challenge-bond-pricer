package pricing

import (
	"fmt"
	"math"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
)

// Fast is the optimised pricer (D15), built after profiling showed the
// reference spends ~80% of its time recounting coupon periods for every
// cash flow (O(N^2) in the number of periods).
//
//   - Built once per instrument: cumulative coupon periods from issue to
//     each period end, so a discount exponent is a subtraction.
//   - Price and its derivative in one pass over the owed flows.
//   - Discount factors by multiplication: one period further on is one more
//     factor of 1/(1+y/f); math.Pow only for the first flow and stubs.
//   - No allocation per call; safe for concurrent use (read-only).
//
// It shares frame() and solve() with the reference pricer, so the business
// rules are identical; only the arithmetic path differs. Tests require it
// to match the reference within 1e-9 (invariant 9).
type Fast struct {
	in      *Instrument
	cum     []float64 // cum[k]: coupon periods from issue to the end of period k
	flowEnd []int     // for flow i, the index of the period whose End is its due date
	uncov   []int     // uncov[i]: flows from i on whose payment date the calendar could not vouch for
}

// Quote is a valuation without per-flow detail.
type Quote struct {
	Dirty, Accrued, Clean float64 // per 100
	Yield                 float64
	D1                    float64 // dDirty/dYield
	Iterations            int
	Uncovered             int // owed payments whose date was decided without a holiday list
}

// NewFast precomputes the cumulative period counts for in.
func NewFast(in *Instrument) (*Fast, error) {
	f := &Fast{in: in, uncov: make([]int, len(in.Flows)+1)}
	for i := len(in.Flows) - 1; i >= 0; i-- {
		f.uncov[i] = f.uncov[i+1]
		if !in.Flows[i].Covered {
			f.uncov[i]++
		}
	}
	if in.Bond.Kind != bond.Fixed {
		return f, nil
	}
	ps := in.Schedule.Periods
	f.cum = make([]float64, len(ps))
	total := 0.0
	for k, p := range ps {
		n, err := in.periodsIn(k, p.Start, p.End)
		if err != nil {
			return nil, err
		}
		total += n
		f.cum[k] = total
	}
	f.flowEnd = make([]int, len(in.Flows))
	k := 0
	for i, fl := range in.Flows {
		for k < len(ps) && ps[k].End < fl.Due {
			k++
		}
		if k == len(ps) || ps[k].End != fl.Due {
			return nil, fmt.Errorf("pricing: flow due %v is not a period end", fl.Due)
		}
		f.flowEnd[i] = k
	}
	return f, nil
}

// periodsIn counts coupon periods from a to b inside schedule period k only
// (same DSC/E rule as Instrument.periods).
func (in *Instrument) periodsIn(k int, a, b date.Date) (float64, error) {
	c := in.Bond.DayCount
	p := in.Schedule.Periods[k]
	var n float64
	for _, r := range p.Notional {
		lo, hi := max(a, p.Start, r.Start), min(b, p.End, r.End)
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
	return n, nil
}

// prep is the per-settlement state: the frame plus the exponent offset.
type prep struct {
	fr    frame
	cumS  float64 // coupon periods from issue to settlement (street case)
	mmT   float64 // years to the last payment (money-market case)
	zeroN float64
}

func (f *Fast) prepare(settle date.Date) (prep, error) {
	in := f.in
	fr, err := in.frame(settle)
	if err != nil {
		return prep{}, err
	}
	pr := prep{fr: fr}
	switch {
	case fr.moneyMarket:
		pr.mmT, err = moneyMarketYears(in.Bond.DayCount, settle, fr.last)
	case in.Bond.Kind == bond.Zero:
		pr.zeroN, err = zeroPeriods(in.Bond, settle, fr.last)
	default:
		k := fr.period
		var within float64
		within, err = in.periodsIn(k, in.Schedule.Periods[k].Start, settle)
		if k > 0 {
			pr.cumS = f.cum[k-1]
		}
		pr.cumS += within
	}
	return pr, err
}

// dirty returns price per 100, first derivative and (unused here) zero.
func (f *Fast) dirty(pr *prep, y float64) (float64, float64, float64) {
	flows := f.in.Flows[pr.fr.first:]
	scale := pr.fr.scale
	var price, d1 float64
	switch {
	case pr.fr.moneyMarket:
		den := 1 + y*pr.mmT
		for _, fl := range flows {
			cf := fl.Amount * scale
			price += cf / den
			d1 -= cf * pr.mmT / (den * den)
		}
	case f.in.Bond.Kind == bond.Zero:
		fq := float64(f.in.Bond.YieldFreq)
		base := 1 + y/fq
		v := math.Pow(base, -pr.zeroN)
		cf := flows[0].Amount * scale
		price, d1 = cf*v, -cf*pr.zeroN/fq*v/base
	default:
		fq := float64(f.in.Bond.Freq)
		base := 1 + y/fq
		inv := 1 / base
		var v, prevN float64
		for i, fl := range flows {
			n := f.cum[f.flowEnd[pr.fr.first+i]] - pr.cumS
			switch delta := n - prevN; {
			case i == 0:
				v = math.Pow(base, -n)
			case delta == 0: // coupon and principal on the same date
			case math.Abs(delta-1) < 1e-12: // the usual case: exactly one period on
				v *= inv
			default: // stub periods
				v *= math.Pow(base, -delta)
			}
			prevN = n
			cf := fl.Amount * scale
			price += cf * v
			d1 -= cf * n / fq * v * inv
		}
	}
	return price, d1, 0
}

// Price values at yield y.
func (f *Fast) Price(settle date.Date, y float64) (Quote, error) {
	if err := checkYield(y); err != nil {
		return Quote{}, err
	}
	pr, err := f.prepare(settle)
	if err != nil {
		return Quote{}, err
	}
	p, d1, _ := f.dirty(&pr, y)
	return Quote{Dirty: p, Accrued: pr.fr.accrued, Clean: p - pr.fr.accrued, Yield: y, D1: d1, Uncovered: f.uncovered(&pr)}, nil
}

// uncovered counts owed payments whose date fell outside the calendar's
// holiday list (the reference pricer turns these into warnings); a lookup
// in the suffix counts built once by NewFast.
func (f *Fast) uncovered(pr *prep) int { return f.uncov[pr.fr.first] }

// Yield solves the yield for a clean price per 100.
func (f *Fast) Yield(settle date.Date, clean float64) (Quote, error) {
	if math.IsNaN(clean) || math.IsInf(clean, 0) || clean <= 0 {
		return Quote{}, fmt.Errorf("pricing: clean price must be a positive number, got %v", clean)
	}
	pr, err := f.prepare(settle)
	if err != nil {
		return Quote{}, err
	}
	dirty := func(y float64) (float64, float64, float64) { return f.dirty(&pr, y) }
	y, iter, err := solve(clean+pr.fr.accrued, f.in.Bond.CouponPct/100, clean, pr.fr.accrued, dirty)
	if err != nil {
		return Quote{}, err
	}
	p, d1, _ := f.dirty(&pr, y)
	return Quote{Dirty: p, Accrued: pr.fr.accrued, Clean: p - pr.fr.accrued, Yield: y, D1: d1, Iterations: iter, Uncovered: f.uncovered(&pr)}, nil
}
