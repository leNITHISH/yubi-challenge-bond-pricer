// Package elasticity covers both readings of "price elasticity" (D14).
//
//  1. Price elasticity to yield: the percentage change in price for a
//     percentage change in yield, (dP/P)/(dy/y) = -modified duration x y.
//  2. Price elasticity of demand: the slope of ln(quantity) on ln(price)
//     fitted by ordinary least squares to (price, quantity) observations;
//     -1.8 means a 1% higher price cuts quantity demanded by about 1.8%.
package elasticity

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

// ToYield is the price elasticity with respect to yield.
func ToYield(modifiedDuration, y float64) float64 { return -modifiedDuration * y }

// Point is one (price, quantity) observation.
type Point struct{ Price, Quantity float64 }

// Fit is a log-log demand regression: ln Q = Intercept + Slope x ln P.
type Fit struct {
	Slope     float64 // the elasticity
	Intercept float64
	R2        float64
	N         int
}

// LogLog fits ln(quantity) on ln(price) by ordinary least squares.
func LogLog(pts []Point) (Fit, error) {
	if len(pts) < 2 {
		return Fit{}, errors.New("elasticity: need at least two points")
	}
	var sx, sy float64
	for i, p := range pts {
		if !(p.Price > 0) || !(p.Quantity > 0) || math.IsInf(p.Price, 0) || math.IsInf(p.Quantity, 0) {
			return Fit{}, fmt.Errorf("elasticity: point %d: price and quantity must be positive numbers", i+1)
		}
		sx += math.Log(p.Price)
		sy += math.Log(p.Quantity)
	}
	n := float64(len(pts))
	mx, my := sx/n, sy/n
	var sxx, sxy, syy float64
	for _, p := range pts {
		dx, dy := math.Log(p.Price)-mx, math.Log(p.Quantity)-my
		sxx += dx * dx
		sxy += dx * dy
		syy += dy * dy
	}
	if sxx == 0 {
		return Fit{}, errors.New("elasticity: all prices are equal, the slope is undefined")
	}
	f := Fit{Slope: sxy / sxx, N: len(pts)}
	f.Intercept = my - f.Slope*mx
	f.R2 = 1
	if syy > 0 {
		f.R2 = sxy * sxy / (sxx * syy)
	}
	return f, nil
}

type file struct {
	Name        *string `json:"name"`
	Description string  `json:"description"`
	Source      *string `json:"source"`
	PointsCSV   *string `json:"points_csv"`
}

// Load reads a demand data set: JSON (name, source, points_csv) plus a CSV
// with header price,quantity.
func Load(path string) (name, source string, pts []Point, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", nil, fmt.Errorf("elasticity: %w", err)
	}
	var f file
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return "", "", nil, fmt.Errorf("elasticity %s: %w", path, err)
	}
	if f.Name == nil || f.Source == nil || f.PointsCSV == nil {
		return "", "", nil, fmt.Errorf("elasticity %s: name, source and points_csv are required", path)
	}
	fh, err := os.Open(filepath.Join(filepath.Dir(path), *f.PointsCSV))
	if err != nil {
		return "", "", nil, fmt.Errorf("elasticity: %w", err)
	}
	defer fh.Close()
	rows, err := csv.NewReader(fh).ReadAll()
	if err != nil {
		return "", "", nil, fmt.Errorf("elasticity: %w", err)
	}
	if len(rows) == 0 || !slices.Equal(rows[0], []string{"price", "quantity"}) {
		return "", "", nil, errors.New("elasticity: header must be price,quantity")
	}
	for i, r := range rows[1:] {
		p, err1 := strconv.ParseFloat(r[0], 64)
		q, err2 := strconv.ParseFloat(r[1], 64)
		if err1 != nil || err2 != nil {
			return "", "", nil, fmt.Errorf("elasticity: line %d: not numbers", i+2)
		}
		pts = append(pts, Point{p, q})
	}
	return *f.Name, *f.Source, pts, nil
}
