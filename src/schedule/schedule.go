// Package schedule turns a term sheet into coupon periods (decisions D7, D8).
//
// The coupon cycle is a sequence of dates one coupon interval apart, all
// computed from one anchor date: the maturity date (generation backwards,
// so any odd period falls at the start), or the first_coupon_date if the term
// sheet gives one (generation forwards, so an odd period falls at the end).
// Interest accrues between the unadjusted cycle dates; only the payment
// moves to a working day.
package schedule

import (
	"errors"
	"fmt"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
)

// Period is one coupon period.
type Period struct {
	Start, End date.Date      // accrual dates, unadjusted (End is also the due date)
	Pay        date.Date      // payment date after holiday adjustment
	Covered    bool           // Pay was decided with a known holiday list
	Notional   []daycount.Ref // regular cycle periods overlapping [Start, End]; ICMA uses them
}

// Schedule is the full set of coupon periods plus the redemption.
type Schedule struct {
	Periods         []Period
	Anchor          date.Date // a regular cycle date
	Maturity        date.Date // due date of redemption, unadjusted
	MaturityPay     date.Date
	MaturityCovered bool
}

// maxPeriods guards against runaway generation (100 years of monthly coupons).
const maxPeriods = 1200

type cycle struct {
	anchor date.Date
	step   int // months
	eom    bool
}

// at returns the k-th cycle date (k may be negative). Each date is computed
// from the anchor directly, so clamping in one month never drifts later ones.
func (c cycle) at(k int) (date.Date, error) {
	d, err := c.anchor.AddMonths(k * c.step)
	if err != nil {
		return 0, err
	}
	if c.eom {
		y, m, _ := d.YMD()
		return date.New(y, m, date.DaysIn(y, m))
	}
	return d, nil
}

// indexAtOrBefore returns the largest k with at(k) <= d.
func (c cycle) indexAtOrBefore(d date.Date) (int, error) {
	ay, am, _ := c.anchor.YMD()
	y, m, _ := d.YMD()
	months := (y-ay)*12 + int(m-am)
	k := months / c.step
	if months < 0 && months%c.step != 0 {
		k-- // floor division
	}
	for i := 0; i < 4; i++ { // at most a couple of corrections are ever needed
		ck, err := c.at(k)
		if err != nil {
			return 0, err
		}
		if ck > d {
			k--
			continue
		}
		next, err := c.at(k + 1)
		if err != nil {
			return 0, err
		}
		if next <= d {
			k++
			continue
		}
		return k, nil
	}
	return 0, fmt.Errorf("schedule: cannot place %v on the coupon cycle", d)
}

// notional returns the regular cycle periods that overlap [start, end].
func (c cycle) notional(start, end date.Date, freq int) ([]daycount.Ref, error) {
	k, err := c.indexAtOrBefore(start)
	if err != nil {
		return nil, err
	}
	var refs []daycount.Ref
	for {
		s, err := c.at(k)
		if err != nil {
			return nil, err
		}
		e, err := c.at(k + 1)
		if err != nil {
			return nil, err
		}
		refs = append(refs, daycount.Ref{Start: s, End: e, Freq: freq, Anchor: c.anchor})
		if e >= end {
			return refs, nil
		}
		if len(refs) > maxPeriods {
			return nil, errors.New("schedule: notional period search did not end")
		}
		k++
	}
}

// Build generates the coupon schedule and payment dates for b.
func Build(b bond.Bond, cal *calendar.Calendar) (Schedule, error) {
	s := Schedule{Maturity: b.Maturity, Anchor: b.Maturity}
	var err error
	s.MaturityPay, s.MaturityCovered, err = cal.Adjust(b.Maturity, b.MaturityRule)
	if err != nil {
		return Schedule{}, err
	}
	if b.Kind == bond.Zero {
		return s, nil
	}

	c := cycle{anchor: b.Maturity, step: 12 / b.Freq, eom: b.EOM}
	if b.HasFirstCoupon {
		c.anchor, s.Anchor = b.FirstCoupon, b.FirstCoupon
	}
	if c.eom && !c.anchor.IsEndOfMonth() {
		return Schedule{}, fmt.Errorf("schedule: eom is true but anchor %v is not a month end", c.anchor)
	}

	// Coupon dates strictly between issue and maturity, in order.
	var dates []date.Date
	if b.HasFirstCoupon {
		for k := 0; ; k++ {
			d, err := c.at(k)
			if err != nil {
				return Schedule{}, err
			}
			if d >= b.Maturity {
				break
			}
			dates = append(dates, d)
			if len(dates) > maxPeriods {
				return Schedule{}, errors.New("schedule: too many coupon periods")
			}
		}
	} else {
		for k := -1; ; k-- {
			d, err := c.at(k)
			if err != nil {
				return Schedule{}, err
			}
			if d <= b.Issue {
				break
			}
			dates = append([]date.Date{d}, dates...)
			if len(dates) > maxPeriods {
				return Schedule{}, errors.New("schedule: too many coupon periods")
			}
		}
	}
	dates = append(dates, b.Maturity)

	start := b.Issue
	for i, end := range dates {
		p := Period{Start: start, End: end}
		if i == len(dates)-1 {
			p.Pay, p.Covered = s.MaturityPay, s.MaturityCovered
		} else if p.Pay, p.Covered, err = cal.Adjust(end, b.CouponRule); err != nil {
			return Schedule{}, err
		}
		if p.Notional, err = c.notional(start, end, b.Freq); err != nil {
			return Schedule{}, err
		}
		s.Periods = append(s.Periods, p)
		start = end
	}
	return s, nil
}

// Fraction is the year fraction of interest accrued from a to b inside p.
// ICMA sums over the notional regular periods, so stubs are measured
// against the coupon period they belong to.
func (p Period) Fraction(c daycount.Convention, a, b date.Date, anchor date.Date) (float64, error) {
	if a < p.Start || b > p.End || b < a {
		return 0, fmt.Errorf("schedule: accrual %v..%v outside period %v..%v", a, b, p.Start, p.End)
	}
	switch c {
	case daycount.ActActICMA:
		var sum float64
		for _, r := range p.Notional {
			lo, hi := max(a, r.Start), min(b, r.End)
			if hi <= lo {
				continue
			}
			f, err := c.YearFraction(lo, hi, r)
			if err != nil {
				return 0, err
			}
			sum += f
		}
		return sum, nil
	case daycount.ActActSEBI:
		return c.YearFraction(a, b, daycount.Ref{Start: p.Start, End: p.End, Anchor: anchor})
	default:
		return c.YearFraction(a, b, daycount.Ref{})
	}
}
