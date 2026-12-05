// Package daycount turns two dates into a day count and a year fraction
// under each supported market convention (decision D6).
package daycount

import (
	"fmt"
	"time"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
)

// Convention identifies a day-count convention. The zero value is invalid,
// so a term sheet that forgets to name one fails instead of defaulting.
type Convention uint8

const (
	_           Convention = iota
	Thirty360US            // 30/360 US (SIA): February end-of-month rules
	Thirty360E             // 30E/360 (Eurobond): 31st -> 30th only. G-Secs, FIMMDA 6.6.1
	Act360                 // actual days / 360
	Act365F                // actual days / 365, every year
	ActActICMA             // actual days / (frequency x actual days in the coupon period)
	ActActSEBI             // actual days / 365 or 366, SEBI NCS rule (see sebiDenominator)
)

var names = map[Convention]string{
	Thirty360US: "30/360 US",
	Thirty360E:  "30E/360",
	Act360:      "ACT/360",
	Act365F:     "ACT/365F",
	ActActICMA:  "ACT/ACT ICMA",
	ActActSEBI:  "ACT/ACT SEBI",
}

// Parse converts a term-sheet string such as "30E/360" to a Convention.
func Parse(s string) (Convention, error) {
	for c, n := range names {
		if n == s {
			return c, nil
		}
	}
	return 0, fmt.Errorf("daycount: unknown convention %q (want one of 30/360 US, 30E/360, ACT/360, ACT/365F, ACT/ACT ICMA, ACT/ACT SEBI)", s)
}

func (c Convention) String() string {
	if n, ok := names[c]; ok {
		return n
	}
	return fmt.Sprintf("Convention(%d)", uint8(c))
}

// Ref describes the coupon period an accrual belongs to. Only ICMA and SEBI
// use it; the other conventions ignore it.
type Ref struct {
	Start, End date.Date // the coupon period containing the accrual
	Freq       int       // coupons per year (ICMA)
	Anchor     date.Date // any regular coupon date (SEBI years run between its anniversaries)
}

// Days returns the day count between a and b (b >= a) under c.
func (c Convention) Days(a, b date.Date) (int, error) {
	if b < a {
		return 0, fmt.Errorf("daycount: end %v is before start %v", b, a)
	}
	switch c {
	case Thirty360US:
		return thirty360US(a, b), nil
	case Thirty360E:
		return thirty360E(a, b), nil
	case Act360, Act365F, ActActICMA, ActActSEBI:
		return int(b - a), nil
	}
	return 0, fmt.Errorf("daycount: invalid convention %v", c)
}

// YearFraction returns the fraction of a year between a and b under c.
func (c Convention) YearFraction(a, b date.Date, r Ref) (float64, error) {
	days, err := c.Days(a, b)
	if err != nil {
		return 0, err
	}
	switch c {
	case Thirty360US, Thirty360E, Act360:
		return float64(days) / 360, nil
	case Act365F:
		return float64(days) / 365, nil
	case ActActICMA:
		if err := r.check(a, b); err != nil {
			return 0, err
		}
		switch r.Freq {
		case 1, 2, 4, 12:
		default:
			return 0, fmt.Errorf("daycount: ICMA needs a frequency of 1, 2, 4 or 12, got %d", r.Freq)
		}
		return float64(days) / (float64(r.Freq) * float64(r.End-r.Start)), nil
	case ActActSEBI:
		if err := r.check(a, b); err != nil {
			return 0, err
		}
		den, err := sebiDenominator(r.End, r.Anchor)
		if err != nil {
			return 0, err
		}
		return float64(days) / float64(den), nil
	}
	return 0, fmt.Errorf("daycount: invalid convention %v", c)
}

func (r Ref) check(a, b date.Date) error {
	if r.End <= r.Start {
		return fmt.Errorf("daycount: coupon period %v..%v is empty", r.Start, r.End)
	}
	if a < r.Start || b > r.End {
		return fmt.Errorf("daycount: accrual %v..%v lies outside coupon period %v..%v", a, b, r.Start, r.End)
	}
	return nil
}

// 30E/360: a 31st becomes the 30th, on either date. Nothing else changes.
func thirty360E(a, b date.Date) int {
	y1, m1, d1 := a.YMD()
	y2, m2, d2 := b.YMD()
	d1, d2 = min(d1, 30), min(d2, 30)
	return 360*(y2-y1) + 30*int(m2-m1) + (d2 - d1)
}

// 30/360 US: as QuantLib's Thirty360(USA). The last day of February counts
// as the 30th when it is the start date (and then also as the end date);
// an end date on the 31st becomes the 30th only if the start is the 30th or 31st.
func thirty360US(a, b date.Date) int {
	y1, m1, d1 := a.YMD()
	y2, m2, d2 := b.YMD()
	if m1 == time.February && a.IsEndOfMonth() {
		if m2 == time.February && b.IsEndOfMonth() {
			d2 = 30
		}
		d1 = 30
	}
	if d2 == 31 && d1 >= 30 {
		d2 = 30
	}
	if d1 == 31 {
		d1 = 30
	}
	return 360*(y2-y1) + 30*int(m2-m1) + (d2 - d1)
}

// sebiDenominator implements the SEBI leap-year rule (circular
// CIR/IMD/DF-1/122/2016, carried into the NCS master circular, Ch. III
// para 4): if 29 Feb falls in "a whole one year period", 366 is the
// denominator for every coupon in that year, "twice" for half-yearly coupons.
//
// The one-year period is (A - 12 months, A], where A is the first
// anniversary of the anchor coupon date on or after periodEnd.
func sebiDenominator(periodEnd, anchor date.Date) (int, error) {
	py, _, _ := periodEnd.YMD()
	ay, _, _ := anchor.YMD()
	k := py - ay // whole years from anchor to the candidate anniversary
	A, err := anchor.AddMonths(12 * k)
	if err != nil {
		return 0, err
	}
	if A < periodEnd {
		k++
		if A, err = anchor.AddMonths(12 * k); err != nil {
			return 0, err
		}
	}
	start, err := anchor.AddMonths(12 * (k - 1))
	if err != nil {
		return 0, err
	}
	sy, _, _ := start.YMD()
	Ay, _, _ := A.YMD()
	for y := sy; y <= Ay; y++ {
		if !date.IsLeap(y) {
			continue
		}
		feb29, err := date.New(y, time.February, 29)
		if err != nil {
			return 0, err
		}
		if start < feb29 && feb29 <= A {
			return 366, nil
		}
	}
	return 365, nil
}
