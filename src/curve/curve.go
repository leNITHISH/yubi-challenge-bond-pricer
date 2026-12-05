// Package curve is a zero-coupon yield curve read from data (decision D12):
// zero rates at node times, linear interpolation on the zero rate, flat
// extrapolation beyond the first and last node (reported, never silent).
package curve

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
)

// Compounding of the quoted zero rates.
type Compounding uint8

const (
	_ Compounding = iota
	Annual
	SemiAnnual
	Continuous
)

// Curve maps time in years (ACT/365F from AsOf) to a zero rate.
type Curve struct {
	Name   string
	Source string
	AsOf   date.Date
	comp   Compounding
	t, z   []float64 // node times (years) and zero rates (decimal)
}

type file struct {
	Name        *string `json:"name"`
	Description string  `json:"description"`
	Source      *string `json:"source"`
	AsOf        *string `json:"as_of"`
	Compounding *string `json:"compounding"`
	DayCount    *string `json:"day_count"`
	NodesCSV    *string `json:"nodes_csv"`
}

// Load reads a curve definition (JSON) and its nodes (CSV with header
// years,zero_pct), resolving the CSV path relative to the JSON file.
func Load(path string) (*Curve, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("curve: %w", err)
	}
	var f file
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("curve %s: %w", path, err)
	}
	switch {
	case f.Name == nil || *f.Name == "", f.Source == nil || *f.Source == "", f.AsOf == nil,
		f.Compounding == nil, f.DayCount == nil, f.NodesCSV == nil:
		return nil, fmt.Errorf("curve %s: name, source, as_of, compounding, day_count and nodes_csv are all required", path)
	}
	c := &Curve{Name: *f.Name, Source: *f.Source}
	if c.AsOf, err = date.Parse(*f.AsOf); err != nil {
		return nil, fmt.Errorf("curve %s: as_of: %w", path, err)
	}
	switch *f.Compounding {
	case "annual":
		c.comp = Annual
	case "semiannual":
		c.comp = SemiAnnual
	case "continuous":
		c.comp = Continuous
	default:
		return nil, fmt.Errorf("curve %s: compounding %q unknown (want annual, semiannual or continuous)", path, *f.Compounding)
	}
	if *f.DayCount != "ACT/365F" {
		return nil, fmt.Errorf("curve %s: day_count must be ACT/365F, got %q", path, *f.DayCount)
	}
	if err := c.loadNodes(filepath.Join(filepath.Dir(path), *f.NodesCSV)); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Curve) loadNodes(path string) error {
	fh, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("curve: %w", err)
	}
	defer fh.Close()
	rows, err := csv.NewReader(fh).ReadAll()
	if err != nil {
		return fmt.Errorf("curve %s: %w", path, err)
	}
	if len(rows) == 0 || !slices.Equal(rows[0], []string{"years", "zero_pct"}) {
		return fmt.Errorf("curve %s: header must be years,zero_pct", path)
	}
	for i, row := range rows[1:] {
		t, err1 := strconv.ParseFloat(row[0], 64)
		z, err2 := strconv.ParseFloat(row[1], 64)
		if err1 != nil || err2 != nil || math.IsNaN(t) || math.IsInf(t, 0) || math.IsNaN(z) || math.IsInf(z, 0) {
			return fmt.Errorf("curve %s line %d: years and zero_pct must be numbers", path, i+2)
		}
		if t <= 0 || t > 100 {
			return fmt.Errorf("curve %s line %d: years must be in (0, 100], got %v", path, i+2, t)
		}
		if z <= -50 || z >= 100 {
			return fmt.Errorf("curve %s line %d: zero_pct must be in (-50, 100), got %v", path, i+2, z)
		}
		if len(c.t) > 0 && t <= c.t[len(c.t)-1] {
			return fmt.Errorf("curve %s line %d: years must increase", path, i+2)
		}
		c.t = append(c.t, t)
		c.z = append(c.z, z/100)
	}
	if len(c.t) < 2 {
		return fmt.Errorf("curve %s: need at least two nodes", path)
	}
	return nil
}

// Time is the ACT/365F year fraction from the curve date to d.
func (c *Curve) Time(d date.Date) float64 { return float64(d-c.AsOf) / 365 }

// Zero returns the zero rate at time t and whether it was extrapolated.
func (c *Curve) Zero(t float64) (z float64, extrapolated bool) {
	n := len(c.t)
	switch {
	case t <= c.t[0]:
		return c.z[0], t < c.t[0]
	case t >= c.t[n-1]:
		return c.z[n-1], t > c.t[n-1]
	}
	i, _ := slices.BinarySearch(c.t, t) // c.t[i-1] < t <= c.t[i]
	w := (t - c.t[i-1]) / (c.t[i] - c.t[i-1])
	return c.z[i-1] + w*(c.z[i]-c.z[i-1]), false
}

// DF returns the discount factor from the curve date to time t.
func (c *Curve) DF(t float64) (df float64, extrapolated bool) {
	if t <= 0 {
		return 1, false
	}
	z, ex := c.Zero(t)
	switch c.comp {
	case Annual:
		return math.Pow(1+z, -t), ex
	case SemiAnnual:
		return math.Pow(1+z/2, -2*t), ex
	default:
		return math.Exp(-z * t), ex
	}
}

// Range returns the first and last node times.
func (c *Curve) Range() (float64, float64) { return c.t[0], c.t[len(c.t)-1] }
