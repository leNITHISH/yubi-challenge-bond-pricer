package elasticity

import (
	"math"
	"testing"
)

// Hand calculation: three points exactly on Q = 100 x P^-1.5
// (P = 1, 2, 4 -> Q = 100, 35.3553..., 12.5) give slope -1.5, intercept
// ln 100, and a perfect fit.
func TestLogLogExact(t *testing.T) {
	pts := []Point{{1, 100}, {2, 100 / math.Pow(2, 1.5)}, {4, 12.5}}
	f, err := LogLog(pts)
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(f.Slope+1.5) > 1e-12 || math.Abs(f.Intercept-math.Log(100)) > 1e-12 || math.Abs(f.R2-1) > 1e-12 {
		t.Errorf("fit %+v", f)
	}
}

// PLAN bond (hand calculation): modified duration 1.7955 at 10%:
// elasticity to yield = -1.7955 x 0.10 = -0.17955.
func TestToYield(t *testing.T) {
	if e := ToYield(1.7955, 0.10); math.Abs(e+0.17955) > 1e-15 {
		t.Errorf("got %v", e)
	}
}

// The synthetic sample was generated with true elasticity -1.8 and 2%
// noise over prices 90-110 (slope standard error about 0.05); the fit must
// land within 0.2 of the truth (a sanity check of the pipeline, not an
// exact value).
func TestSyntheticSampleRecoversTruth(t *testing.T) {
	name, _, pts, err := Load("../../data/demand/synthetic-demand.json")
	if err != nil {
		t.Fatal(err)
	}
	f, err := LogLog(pts)
	if err != nil {
		t.Fatal(err)
	}
	if name != "SYNTHETIC-DEMAND" || f.N != 41 || math.Abs(f.Slope+1.8) > 0.2 {
		t.Errorf("%s: %+v", name, f)
	}
}

func TestRejects(t *testing.T) {
	for name, pts := range map[string][]Point{
		"one point":      {{100, 5}},
		"zero price":     {{0, 5}, {100, 4}},
		"negative qty":   {{99, -5}, {100, 4}},
		"equal prices":   {{100, 5}, {100, 4}},
		"infinite price": {{math.Inf(1), 5}, {100, 4}},
		"NaN quantity":   {{99, math.NaN()}, {100, 4}},
	} {
		if _, err := LogLog(pts); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
