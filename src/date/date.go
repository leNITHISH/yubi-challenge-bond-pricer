// Package date is a calendar date with no time of day and no time zone.
// Bond maths only ever needs whole days, and time.Time would drag in zones
// and daylight saving. The calendar arithmetic itself is done by the
// standard library (time.Date); we only store the result as a day number.
package date

import (
	"fmt"
	"time"
)

// Date counts days since 1970-01-01. Subtracting two Dates gives the actual
// number of days between them, and comparing them with < works directly.
type Date int32

// MinYear and MaxYear bound accepted input; anything outside is a typo.
const (
	MinYear = 1900
	MaxYear = 2200
)

const isoLayout = "2006-01-02"

// New returns the date y-m-d, or an error if it does not exist (31 April,
// 29 Feb in a non-leap year) or is outside MinYear..MaxYear.
func New(y int, m time.Month, d int) (Date, error) {
	if y < MinYear || y > MaxYear {
		return 0, fmt.Errorf("date: year %d outside %d..%d", y, MinYear, MaxYear)
	}
	t := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	// time.Date silently normalises 30 Feb to 1 or 2 Mar; reject that.
	if t.Year() != y || t.Month() != m || t.Day() != d {
		return 0, fmt.Errorf("date: %04d-%02d-%02d does not exist", y, int(m), d)
	}
	return Date(t.Unix() / 86400), nil
}

// Parse reads an ISO date such as "2024-12-14".
func Parse(s string) (Date, error) {
	t, err := time.Parse(isoLayout, s)
	if err != nil {
		return 0, fmt.Errorf("date: %q is not a valid YYYY-MM-DD date", s)
	}
	return New(t.Year(), t.Month(), t.Day())
}

func (d Date) toTime() time.Time { return time.Unix(int64(d)*86400, 0).UTC() }

// YMD returns year, month and day of month.
func (d Date) YMD() (int, time.Month, int) { return d.toTime().Date() }

// Weekday returns the day of the week.
func (d Date) Weekday() time.Weekday { return d.toTime().Weekday() }

// String formats the date as YYYY-MM-DD.
func (d Date) String() string { return d.toTime().Format(isoLayout) }

// IsLeap reports whether y is a Gregorian leap year.
func IsLeap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

// DaysIn returns the number of days in month m of year y.
func DaysIn(y int, m time.Month) int {
	switch m {
	case time.February:
		if IsLeap(y) {
			return 29
		}
		return 28
	case time.April, time.June, time.September, time.November:
		return 30
	}
	return 31
}

// IsEndOfMonth reports whether d is the last day of its month.
func (d Date) IsEndOfMonth() bool {
	y, m, dd := d.YMD()
	return dd == DaysIn(y, m)
}

// AddMonths moves d by n months, keeping the day of month but clamping it
// to the last day of the target month: 31 Jan + 1 month = 28 or 29 Feb.
func (d Date) AddMonths(n int) (Date, error) {
	y, m, dd := d.YMD()
	total := y*12 + int(m-1) + n
	ny, nm := total/12, time.Month(total%12+1)
	if total < 0 {
		return 0, fmt.Errorf("date: %v + %d months is before year 0", d, n)
	}
	return New(ny, nm, min(dd, DaysIn(ny, nm)))
}

// MarshalText writes the date as YYYY-MM-DD (used by encoding/json).
func (d Date) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// UnmarshalText reads a YYYY-MM-DD date.
func (d *Date) UnmarshalText(b []byte) error {
	v, err := Parse(string(b))
	if err != nil {
		return err
	}
	*d = v
	return nil
}
