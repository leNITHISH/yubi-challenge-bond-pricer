package pricing

import (
	"fmt"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
)

// Risk (feature 2). All measures are on the dirty price per 100, from the
// analytic first and second derivatives of price with respect to yield:
//
//	modified duration = -P'/P      (fractional price change per unit of yield)
//	convexity         =  P''/P
//	DV01              = -P' x 0.0001  (price change for a 1 bp yield rise, per 100)
//	Macaulay duration = sum(PV x time in years) / P
//
// For the money-market case modified duration is t/(1+yt), which the
// derivative gives directly; Macaulay/(1+y/f) would be wrong there.
type Risk struct {
	Result    Result // the valuation the risk is measured at
	Macaulay  float64
	Modified  float64
	Convexity float64
	DV01      float64
	Shocks    []Shock
	SkippedBp []float64 // requested shifts whose yield would leave the solver's range
}

// Shock compares full repricing with the duration and duration+convexity
// estimates for a parallel yield shift.
type Shock struct {
	ShiftBp     float64 `json:"shift_bp"`
	Yield       float64 `json:"yield"`
	Full        float64 `json:"full"`         // dirty price, full repricing
	DurationEst float64 `json:"duration_est"` // P (1 - D dy)
	DurConvEst  float64 `json:"dur_conv_est"` // P (1 - D dy + C dy^2 / 2)
}

// DefaultShocksBp are the parallel shifts reported when none are given.
var DefaultShocksBp = []float64{-200, -100, -50, -25, 25, 50, 100, 200}

// Risk measures duration, convexity and DV01 at yield y and reprices
// under each parallel shift in shocksBp. A shift that would take the yield
// outside the solver's range is listed in Skipped rather than failing the
// whole result (a 99% yield still has duration; it just has no +200 bp).
func (in *Instrument) Risk(settle date.Date, y float64, shocksBp []float64) (Risk, error) {
	if err := checkYield(y); err != nil {
		return Risk{}, err
	}
	st, err := in.prepare(settle)
	if err != nil {
		return Risk{}, err
	}
	p, d1, d2 := st.dirty(y)
	if p <= 0 {
		return Risk{}, fmt.Errorf("pricing: non-positive price %v", p)
	}
	rk := Risk{Result: st.result(y), Modified: -d1 / p, Convexity: d2 / p, DV01: -d1 * 1e-4}
	for _, r := range rk.Result.Rows {
		years := r.Periods
		if !st.moneyMarket {
			years = r.Periods / st.freq
		}
		rk.Macaulay += r.PV * years
	}
	rk.Macaulay /= p
	for _, bp := range shocksBp {
		dy := bp / 10000
		ys := y + dy
		if checkYield(ys) != nil {
			rk.SkippedBp = append(rk.SkippedBp, bp)
			continue
		}
		full, _, _ := st.dirty(ys)
		rk.Shocks = append(rk.Shocks, Shock{
			ShiftBp: bp, Yield: ys, Full: full,
			DurationEst: p * (1 - rk.Modified*dy),
			DurConvEst:  p * (1 - rk.Modified*dy + rk.Convexity*dy*dy/2),
		})
	}
	return rk, nil
}
