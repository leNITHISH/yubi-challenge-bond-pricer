package pricing

import (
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
func (in *Instrument) YieldToWorst(settle date.Date, clean float64) ([]Scenario, int, error) {
	list, err := in.scenarios(settle)
	if err != nil {
		return nil, 0, err
	}
	worst := 0
	for i := range list {
		r, err := list[i].Truncated.Yield(settle, clean)
		if err != nil {
			return nil, 0, fmt.Errorf("%s %v: %w", list[i].Label, list[i].Date, err)
		}
		list[i].Result = r
		if r.Yield < list[worst].Result.Yield {
			worst = i
		}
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
