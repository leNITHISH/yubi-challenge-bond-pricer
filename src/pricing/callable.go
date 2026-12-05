package pricing

import (
	"errors"
	"fmt"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/cashflow"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
)

// Yield to call / yield to worst (P4). Each call date is treated as if the
// bond simply matured there, repaying outstanding principal at the call
// price. Yield to worst is the lowest yield over maturity and every call the
// buyer is still entitled to. This is a scenario check, not an option model:
// it does not ask whether calling is worth it to the issuer, only what the
// buyer earns if it happens.

// Scenario is one possible redemption date and the result of valuing to it.
type Scenario struct {
	Label     string    // "maturity" or "call"
	Date      date.Date // redemption due date
	PricePct  float64   // redemption price per 100 of outstanding face
	Result    Result
	Truncated *Instrument
	// Set by YieldToWorst when no yield in the solver's range gives the
	// price: the scenario is reported instead of failing the valuation.
	// BelowRange means the yield is under the range's lower bound, so it is
	// lower than any solved yield.
	Err        error
	BelowRange bool
}

// ToCall returns the instrument as if redeemed on call c.
func (in *Instrument) ToCall(c bond.Call) (*Instrument, error) {
	k := -1
	for i, p := range in.Schedule.Periods {
		if p.End == c.Date {
			k = i
		}
	}
	if k < 0 {
		return nil, fmt.Errorf("pricing: call date %v is not a coupon date", c.Date)
	}
	out := &Instrument{Bond: in.Bond, Schedule: in.Schedule}
	out.Bond.Maturity = c.Date
	out.Bond.Calls = nil
	out.Schedule.Periods = in.Schedule.Periods[:k+1]
	out.Schedule.Maturity = c.Date
	out.Schedule.MaturityPay = in.Schedule.Periods[k].Pay // paid with the coupon due that day
	out.Schedule.MaturityCovered = in.Schedule.Periods[k].Covered
	var outstanding float64
	for _, f := range in.Flows {
		if f.Due > c.Date || (f.Due == c.Date && f.Kind == cashflow.Principal) {
			continue
		}
		out.Flows = append(out.Flows, f)
		if f.Kind == cashflow.Coupon && f.Due == c.Date {
			outstanding = f.Outstanding
		}
	}
	out.Flows = append(out.Flows, cashflow.Flow{
		Kind: cashflow.Principal, Due: c.Date, Pay: out.Schedule.MaturityPay,
		Record:  c.Date - date.Date(in.Bond.RecordDays),
		Covered: out.Schedule.MaturityCovered, Amount: outstanding * c.Price / 100, Outstanding: outstanding,
	})
	return out, nil
}

// scenarios lists maturity and every call the buyer settling on settle is
// still entitled to (call date after settlement, settlement on or before
// that redemption's record date).
func (in *Instrument) scenarios(settle date.Date) ([]Scenario, error) {
	list := []Scenario{{Label: "maturity", Date: in.Bond.Maturity, PricePct: 100, Truncated: in}}
	for _, c := range in.Bond.Calls {
		if c.Date <= settle || settle > c.Date-date.Date(in.Bond.RecordDays) {
			continue
		}
		t, err := in.ToCall(c)
		if err != nil {
			return nil, err
		}
		list = append(list, Scenario{Label: "call", Date: c.Date, PricePct: c.Price, Truncated: t})
	}
	return list, nil
}

// YieldToWorst solves the yield to maturity and to every remaining call
// for a clean price, and returns all of them plus the index of the lowest.
//
// A call days away can need a yield outside the solver's range: paying
// 112.15 dirty to receive 109.50 in 15 days is about -57% a year simple
// interest ((109.50/112.15 - 1) x 365/15). Such a
// scenario keeps its error instead of failing the whole valuation. If its
// yield is below the range it is the worst case; above the range it never is.
func (in *Instrument) YieldToWorst(settle date.Date, clean float64) ([]Scenario, int, error) {
	list, err := in.scenarios(settle)
	if err != nil {
		return nil, 0, err
	}
	for i := range list {
		r, err := list[i].Truncated.Yield(settle, clean)
		var re *RangeError
		switch {
		case errors.As(err, &re):
			list[i].Err, list[i].BelowRange = err, re.Below
		case err != nil:
			return nil, 0, fmt.Errorf("%s %v: %w", list[i].Label, list[i].Date, err)
		default:
			list[i].Result = r
		}
	}
	worst := -1
	for i, s := range list {
		switch {
		case s.Err != nil && !s.BelowRange: // yield above the range: never the lowest
		case worst < 0:
			worst = i
		case list[worst].BelowRange: // already below every solvable yield
		case s.BelowRange || s.Result.Yield < list[worst].Result.Yield:
			worst = i
		}
	}
	if worst < 0 {
		return nil, 0, fmt.Errorf("pricing: no redemption scenario has a yield in (%v%%, %v%%)", yieldLo*100, yieldHi*100)
	}
	return list, worst, nil
}

// PriceToWorst prices to maturity and to every remaining call at yield y
// and returns all of them plus the index of the lowest clean price (the
// price a buyer should pay to be sure of earning y).
func (in *Instrument) PriceToWorst(settle date.Date, y float64) ([]Scenario, int, error) {
	list, err := in.scenarios(settle)
	if err != nil {
		return nil, 0, err
	}
	worst := 0
	for i := range list {
		r, err := list[i].Truncated.Price(settle, y)
		if err != nil {
			return nil, 0, fmt.Errorf("%s %v: %w", list[i].Label, list[i].Date, err)
		}
		list[i].Result = r
		if r.Clean < list[worst].Result.Clean {
			worst = i
		}
	}
	return list, worst, nil
}
