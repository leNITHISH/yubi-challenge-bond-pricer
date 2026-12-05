// Package engine wires the data files together: it loads a term sheet,
// finds its calendar, and builds the schedule and cash flows. The CLI and
// the HTTP server call this instead of repeating the steps.
package engine

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/cashflow"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/schedule"
)

// Build turns a validated bond into an instrument, loading its calendar
// from calendarDir/<calendar>.json.
func Build(b bond.Bond, calendarDir string) (*pricing.Instrument, error) {
	if strings.ContainsAny(b.Calendar, `/\`) || strings.Contains(b.Calendar, "..") {
		return nil, fmt.Errorf("engine: calendar name %q must be a plain name", b.Calendar)
	}
	cal, err := calendar.Load(filepath.Join(calendarDir, b.Calendar+".json"))
	if err != nil {
		return nil, err
	}
	s, err := schedule.Build(b, cal)
	if err != nil {
		return nil, err
	}
	flows, err := cashflow.Build(b, s)
	if err != nil {
		return nil, err
	}
	return &pricing.Instrument{Bond: b, Schedule: s, Flows: flows}, nil
}

// Load reads a term sheet file and builds it.
func Load(bondPath, calendarDir string) (*pricing.Instrument, error) {
	b, err := bond.Load(bondPath)
	if err != nil {
		return nil, err
	}
	return Build(b, calendarDir)
}
