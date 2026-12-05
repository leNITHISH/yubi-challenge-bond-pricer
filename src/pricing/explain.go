package pricing

import (
	"fmt"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/cashflow"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/money"
)

// Explain (feature 1): every cash flow of a valuation with its scheduled
// and paid dates, accrual day-count fraction, discounting and present
// value. The unrounded PVs add up to the dirty price exactly (invariant 8);
// the published figures are rounded once, and any difference between the
// rounded sum and the published dirty price is shown, not hidden.

// ExplainRow is one cash flow line.
type ExplainRow struct {
	Kind             string    `json:"kind"`
	Due              date.Date `json:"due"`
	Paid             date.Date `json:"paid"`
	AccrualStart     date.Date `json:"accrual_start,omitzero"`
	AccrualEnd       date.Date `json:"accrual_end,omitzero"`
	DayCountFraction float64   `json:"day_count_fraction"` // coupon accrual fraction; 0 for principal
	Amount           float64   `json:"amount"`             // rupees per bond
	Exponent         float64   `json:"discount_exponent"`  // see Explanation.ExponentUnit
	DF               float64   `json:"discount_factor"`
	PV               float64   `json:"pv_per_100"`
	ToSeller         bool      `json:"to_seller"` // ex-interest: paid to the seller, not valued
}

// Explanation is a full, self-checking valuation breakdown.
type Explanation struct {
	BondID           string         `json:"bond_id"`
	Settlement       date.Date      `json:"settlement"`
	Method           string         `json:"method"`        // street, money market, zero curve
	ExponentUnit     string         `json:"exponent_unit"` // coupon periods, or years
	Rows             []ExplainRow   `json:"rows"`
	SumPV            float64        `json:"sum_pv"` // unrounded, equals Dirty
	Dirty            float64        `json:"dirty"`
	Accrued          float64        `json:"accrued"`
	Clean            float64        `json:"clean"`
	Yield            float64        `json:"yield"`
	Published        Published      `json:"published"`
	SumPVRounded     money.Per100E4 `json:"sum_pv_rounded"`
	RoundingResidual money.Per100E4 `json:"rounding_residual"` // published dirty - rounded sum
	ExInterest       bool           `json:"ex_interest"`
	Warnings         []string       `json:"warnings"`
}

// Explain breaks a Result for this instrument into its cash-flow rows.
func (in *Instrument) Explain(r Result) (Explanation, error) {
	e := Explanation{
		BondID: in.Bond.ID, Settlement: r.Settlement, Dirty: r.Dirty, Accrued: r.Accrued, Clean: r.Clean,
		Yield: r.Yield, ExInterest: r.ExInterest, Warnings: r.Warnings,
	}
	switch {
	case r.Curve != "":
		e.Method, e.ExponentUnit = "zero curve "+r.Curve, "years from curve date"
	case r.MoneyMarket:
		e.Method, e.ExponentUnit = "money market", "years"
	default:
		e.Method, e.ExponentUnit = "street", "coupon periods"
	}
	if e.Warnings == nil {
		e.Warnings = []string{}
	}
	valued := map[date.Date]bool{}
	for _, row := range r.Rows {
		valued[row.Flow.Due] = true
	}
	// Flows owed after settlement that the buyer does not receive (ex-interest).
	for _, f := range in.Flows {
		if f.Due > r.Settlement && !valued[f.Due] {
			e.Rows = append(e.Rows, rowOf(f, 0, 0, 0, true))
		}
	}
	for _, row := range r.Rows {
		e.Rows = append(e.Rows, rowOf(row.Flow, row.Periods, row.DF, row.PV, false))
		e.SumPV += row.PV
	}
	var err error
	if e.Published, err = r.Publish(); err != nil {
		return e, err
	}
	if e.SumPVRounded, err = money.RoundPer100(e.SumPV); err != nil {
		return e, err
	}
	e.RoundingResidual = e.Published.Dirty - e.SumPVRounded
	if d := e.RoundingResidual; d > 2 || d < -2 {
		return e, fmt.Errorf("pricing: explain rows sum to %v but dirty is %v", e.SumPVRounded, e.Published.Dirty)
	}
	return e, nil
}

func rowOf(f cashflow.Flow, exp, df, pv float64, toSeller bool) ExplainRow {
	return ExplainRow{
		Kind: f.Kind.String(), Due: f.Due, Paid: f.Pay, AccrualStart: f.AccrualStart, AccrualEnd: f.AccrualEnd,
		DayCountFraction: f.YearFraction, Amount: f.Amount, Exponent: exp, DF: df, PV: pv, ToSeller: toSeller,
	}
}
