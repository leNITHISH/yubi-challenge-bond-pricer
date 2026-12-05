// Package calendar decides which days are working days, from a calendar
// file in data/ (decision D9). Nothing about any real calendar is in code.
package calendar

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
)

// Calendar holds weekly offs and listed holidays for a date range.
// Outside that range only the weekly offs are known.
type Calendar struct {
	Name               string
	validFrom, validTo date.Date
	sunday             bool
	saturdayOff        [6]bool // saturdayOff[n]: the n-th Saturday of a month is off
	holidays           map[date.Date]string
}

// Rule says which way to move a payment that falls on a non-working day.
type Rule uint8

const (
	_         Rule = iota
	Following      // next working day (SEBI: coupon payments)
	Preceding      // previous working day (SEBI: redemption at maturity)
)

// file mirrors the JSON calendar definition. Pointers let Load tell a
// missing field from a zero value.
type file struct {
	Name        *string `json:"name"`
	Description string  `json:"description"`
	Source      *string `json:"source"`
	ValidFrom   *string `json:"valid_from"`
	ValidTo     *string `json:"valid_to"`
	WeeklyOff   *struct {
		Sunday           bool  `json:"sunday"`
		SaturdaysOfMonth []int `json:"saturdays_of_month"`
	} `json:"weekly_off"`
	HolidaysCSV *string `json:"holidays_csv"`
}

var holidayKinds = []string{"ni_act", "ni_act_and_rtgs", "closing_of_accounts"}

// Load reads a calendar definition (JSON) and its holiday list (CSV with
// header date,name,kind), resolving the CSV path relative to the JSON file.
func Load(path string) (*Calendar, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("calendar: %w", err)
	}
	var f file
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("calendar %s: %w", path, err)
	}
	switch {
	case f.Name == nil || *f.Name == "":
		return nil, fmt.Errorf("calendar %s: missing name", path)
	case f.Source == nil || *f.Source == "":
		return nil, fmt.Errorf("calendar %s: missing source", path)
	case f.ValidFrom == nil, f.ValidTo == nil:
		return nil, fmt.Errorf("calendar %s: missing valid_from or valid_to", path)
	case f.WeeklyOff == nil:
		return nil, fmt.Errorf("calendar %s: missing weekly_off", path)
	case f.HolidaysCSV == nil:
		return nil, fmt.Errorf("calendar %s: missing holidays_csv", path)
	}
	c := &Calendar{Name: *f.Name, sunday: f.WeeklyOff.Sunday, holidays: map[date.Date]string{}}
	if c.validFrom, err = date.Parse(*f.ValidFrom); err != nil {
		return nil, fmt.Errorf("calendar %s: valid_from: %w", path, err)
	}
	if c.validTo, err = date.Parse(*f.ValidTo); err != nil {
		return nil, fmt.Errorf("calendar %s: valid_to: %w", path, err)
	}
	if c.validTo < c.validFrom {
		return nil, fmt.Errorf("calendar %s: valid_to %v is before valid_from %v", path, c.validTo, c.validFrom)
	}
	for _, n := range f.WeeklyOff.SaturdaysOfMonth {
		if n < 1 || n > 5 {
			return nil, fmt.Errorf("calendar %s: saturdays_of_month entry %d not in 1..5", path, n)
		}
		c.saturdayOff[n] = true
	}
	csvPath := filepath.Join(filepath.Dir(path), *f.HolidaysCSV)
	if err := c.loadHolidays(csvPath); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Calendar) loadHolidays(path string) error {
	fh, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("calendar: %w", err)
	}
	defer fh.Close()
	rows, err := csv.NewReader(fh).ReadAll()
	if err != nil {
		return fmt.Errorf("calendar %s: %w", path, err)
	}
	if len(rows) == 0 || !slices.Equal(rows[0], []string{"date", "name", "kind"}) {
		return fmt.Errorf("calendar %s: header must be date,name,kind", path)
	}
	for i, row := range rows[1:] {
		line := i + 2
		d, err := date.Parse(row[0])
		if err != nil {
			return fmt.Errorf("calendar %s line %d: %w", path, line, err)
		}
		if d < c.validFrom || d > c.validTo {
			return fmt.Errorf("calendar %s line %d: %v is outside %v..%v", path, line, d, c.validFrom, c.validTo)
		}
		if _, dup := c.holidays[d]; dup {
			return fmt.Errorf("calendar %s line %d: %v listed twice", path, line, d)
		}
		if !slices.Contains(holidayKinds, row[2]) {
			return fmt.Errorf("calendar %s line %d: unknown kind %q", path, line, row[2])
		}
		c.holidays[d] = row[1]
	}
	return nil
}

// Covers reports whether the holiday list is known for d.
func (c *Calendar) Covers(d date.Date) bool { return d >= c.validFrom && d <= c.validTo }

// IsWorkingDay reports whether d is a working day. Outside the covered
// range only weekly offs are applied; check Covers to know.
func (c *Calendar) IsWorkingDay(d date.Date) bool {
	switch d.Weekday() {
	case time.Sunday:
		if c.sunday {
			return false
		}
	case time.Saturday:
		_, _, day := d.YMD()
		if c.saturdayOff[(day-1)/7+1] {
			return false
		}
	}
	_, holiday := c.holidays[d]
	return !holiday
}

// maxShift bounds the search: no real calendar has a month without a working day.
const maxShift = 31

// Adjust moves d to a working day by rule. covered is false if any day
// it looked at lies outside the calendar's known range, so the caller can
// flag "holidays unknown".
func (c *Calendar) Adjust(d date.Date, r Rule) (adjusted date.Date, covered bool, err error) {
	var step date.Date
	switch r {
	case Following:
		step = 1
	case Preceding:
		step = -1
	default:
		return 0, false, errors.New("calendar: invalid adjustment rule")
	}
	covered = true
	for i := 0; i <= maxShift; i++ {
		covered = covered && c.Covers(d)
		if c.IsWorkingDay(d) {
			return d, covered, nil
		}
		d += step
	}
	return 0, false, fmt.Errorf("calendar %s: no working day within %d days", c.Name, maxShift)
}
