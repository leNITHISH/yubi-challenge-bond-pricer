package pricing_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
)

// benchBond builds a deterministic synthetic bond (no randomness).
func benchBond(tb testing.TB, dir string, years, freq int, dc daycount.Convention) *pricing.Instrument {
	tb.Helper()
	issue := d(tb, "2020-01-15")
	mat, err := issue.AddMonths(12 * years)
	if err != nil {
		tb.Fatal(err)
	}
	b := bond.Bond{ID: fmt.Sprintf("B%dy%df", years, freq), Kind: bond.Fixed, Face: 100, CouponPct: 7.5, Freq: freq,
		Issue: issue, Maturity: mat, DayCount: dc, Calendar: "none",
		CouponRule: calendar.Following, MaturityRule: calendar.Preceding, MaturityInterest: bond.FullPeriod,
		CouponRounding: bond.RoundNone}
	in, err := engine.Build(b, dir)
	if err != nil {
		tb.Fatal(err)
	}
	return in
}

type benchCase struct {
	name   string
	in     *pricing.Instrument
	settle date.Date
}

func benchCases(b *testing.B) []benchCase {
	dir := noHolidayDir(b)
	settle := d(b, "2023-06-17") // before the 5-year bond matures (Jan 2025)
	return []benchCase{
		{"5y-semi-ICMA", benchBond(b, dir, 5, 2, daycount.ActActICMA), settle},
		{"10y-semi-30E", benchBond(b, dir, 10, 2, daycount.Thirty360E), settle},
		{"10y-annual-SEBI", benchBond(b, dir, 10, 1, daycount.ActActSEBI), settle},
		{"30y-monthly-ICMA", benchBond(b, dir, 30, 12, daycount.ActActICMA), settle},
	}
}

// Price from yield, including per-valuation setup (the full public call).
func BenchmarkPrice(b *testing.B) {
	for _, c := range benchCases(b) {
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.in.Price(c.settle, 0.0812); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Yield from clean price (Newton with bisection fallback).
func BenchmarkYield(b *testing.B) {
	for _, c := range benchCases(b) {
		r, err := c.in.Price(c.settle, 0.0812)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := c.in.Yield(c.settle, r.Clean); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Loading and building a term sheet from disk, measured separately so file
// I/O and JSON do not hide pricing cost.
func BenchmarkLoad(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := engine.Load("../../data/bonds/sebi-ncs-example.json", calendars); err != nil {
			b.Fatal(err)
		}
	}
}

// The fast path (D15) on the same bonds, for comparison with the reference.
func BenchmarkFastPrice(b *testing.B) {
	for _, c := range benchCases(b) {
		f, err := pricing.NewFast(c.in)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := f.Price(c.settle, 0.0812); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkFastYield(b *testing.B) {
	for _, c := range benchCases(b) {
		f, err := pricing.NewFast(c.in)
		if err != nil {
			b.Fatal(err)
		}
		q, err := f.Price(c.settle, 0.0812)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(c.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := f.Yield(c.settle, q.Clean); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Latency percentiles (PLAN P8): one fast-path call is too short to time
// reliably on its own, so time batches of 100 and report per-call p50/p99.
func BenchmarkLatency(b *testing.B) {
	for _, c := range benchCases(b) {
		f, err := pricing.NewFast(c.in)
		if err != nil {
			b.Fatal(err)
		}
		q, err := f.Price(c.settle, 0.0812)
		if err != nil {
			b.Fatal(err)
		}
		for _, op := range []string{"price", "yield"} {
			b.Run(c.name+"/"+op, func(b *testing.B) {
				const batch = 100
				var samples []float64
				for b.Loop() {
					start := time.Now()
					for i := 0; i < batch; i++ {
						if op == "price" {
							f.Price(c.settle, 0.0812)
						} else {
							f.Yield(c.settle, q.Clean)
						}
					}
					samples = append(samples, float64(time.Since(start).Nanoseconds())/batch)
				}
				slices.Sort(samples)
				b.ReportMetric(samples[len(samples)/2], "p50-ns/call")
				b.ReportMetric(samples[min(len(samples)-1, len(samples)*99/100)], "p99-ns/call")
			})
		}
	}
}
