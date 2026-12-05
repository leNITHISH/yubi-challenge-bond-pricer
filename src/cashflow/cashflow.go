// Package cashflow turns a schedule into the payments a holder receives:
// coupon amounts, redemption, payment dates and record dates.
package cashflow

import (
	"fmt"
	"math"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/schedule"
)

// Kind of payment.
type Kind uint8

const (
	_         Kind = iota
	Coupon         // interest
	Principal      // redemption of face value
)

func (k Kind) String() string {
	switch k {
	case Coupon:
		return "coupon"
	case Principal:
		return "principal"
	}
	return "unknown"
}

// Flow is one payment per bond, in rupees.
type Flow struct {
	Kind                     Kind
	AccrualStart, AccrualEnd date.Date // coupons only
	YearFraction             float64   // coupons only
	Due                      date.Date // scheduled date, unadjusted
	Pay                      date.Date // working day the money moves
	Record                   date.Date // holders on this date receive the payment
	Covered                  bool      // Pay decided with a known holiday list
	Amount                   float64
}

// Build lists every payment of b in date order, coupon before principal on
// the same day.
func Build(b bond.Bond, s schedule.Schedule) ([]Flow, error) {
	var flows []Flow
	rate := b.CouponPct / 100
	for i, p := range s.Periods {
		end := p.End
		last := i == len(s.Periods)-1
		if last && b.MaturityInterest == bond.ToPaymentDate && p.Pay < end {
			end = p.Pay
		}
		yf, err := p.Fraction(b.DayCount, p.Start, end, s.Anchor)
		if err != nil {
			return nil, err
		}
		amt, err := round(float64(b.Face)*rate*yf, b.CouponRounding)
		if err != nil {
			return nil, err
		}
		flows = append(flows, Flow{
			Kind: Coupon, AccrualStart: p.Start, AccrualEnd: end, YearFraction: yf,
			Due: p.End, Pay: p.Pay, Record: p.End - date.Date(b.RecordDays),
			Covered: p.Covered, Amount: amt,
		})
	}
	flows = append(flows, Flow{
		Kind: Principal, Due: s.Maturity, Pay: s.MaturityPay,
		Record: s.Maturity - date.Date(b.RecordDays), Covered: s.MaturityCovered,
		Amount: float64(b.Face),
	})
	return flows, nil
}

// round applies the term sheet's coupon rounding; ties go away from zero (D17).
func round(x float64, r bond.Rounding) (float64, error) {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0, fmt.Errorf("cashflow: coupon amount %v is not a number", x)
	}
	switch r {
	case bond.RoundRupee:
		return math.Round(x), nil
	case bond.RoundPaise:
		return math.Round(x*100) / 100, nil
	case bond.RoundNone:
		return x, nil
	}
	return 0, fmt.Errorf("cashflow: invalid rounding %d", r)
}
