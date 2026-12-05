package pricing

import (
	"fmt"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/curve"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
)

// PriceCurve values the bond by discounting each cash flow the buyer will
// receive on the zero curve (D12):
//
//	PV = CF x DF(t_pay) / DF(t_settle),   t = ACT/365F years from the curve date
//
// Curve pricing is a theoretical value, so it discounts to the date the
// money actually moves (payment date, D37), unlike yield-to-price, which
// follows SEBI's due-date rule. Dividing by DF(t_settle) moves the value
// forward to settlement when the curve date is earlier (D38).
// The result's Yield is the yield to maturity implied by the curve price.
func (in *Instrument) PriceCurve(settle date.Date, c *curve.Curve) (Result, error) {
	if settle < c.AsOf {
		return Result{}, fmt.Errorf("pricing: settlement %v is before the curve date %v", settle, c.AsOf)
	}
	st, err := in.prepare(settle)
	if err != nil {
		return Result{}, err
	}
	dfSettle, _ := c.DF(c.Time(settle))
	res := Result{Settlement: settle, Accrued: st.accrued, ExInterest: st.exInterest, Warnings: st.warnings, Curve: c.Name}
	lo, hi := c.Range()
	extrapolated := false
	for _, r := range st.rows {
		t := c.Time(r.Flow.Pay)
		df, ex := c.DF(t)
		extrapolated = extrapolated || ex
		r.Periods = t
		r.DF = df / dfSettle
		r.PV = r.Flow.Amount * st.scale * r.DF
		res.Dirty += r.PV
		res.Rows = append(res.Rows, r)
	}
	if extrapolated {
		res.Warnings = append(res.Warnings, fmt.Sprintf("curve %s extrapolated flat outside its nodes (%.4g to %.4g years)", c.Name, lo, hi))
	}
	res.Clean = res.Dirty - res.Accrued
	implied, err := in.Yield(settle, res.Clean)
	if err != nil {
		return Result{}, fmt.Errorf("pricing: implied yield of curve price: %w", err)
	}
	res.Yield = implied.Yield
	return res, nil
}
