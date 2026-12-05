package pricing_test

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/curve"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
)

// Invariant 8: explain rows sum to the dirty price, on every pricing branch.
func TestExplainRowsSumToDirty(t *testing.T) {
	sebi := load(t, "sebi-ncs-example.json")
	c, err := curve.Load("../../data/curves/sample-inr-zero.json")
	if err != nil {
		t.Fatal(err)
	}
	zero := bond.Bond{ID: "zero", Kind: bond.Zero, Face: 100, Issue: d(t, "2024-01-01"), Maturity: d(t, "2031-06-30"),
		DayCount: daycount.Act365F, Calendar: "none", MaturityRule: calendar.Preceding, YieldFreq: 2}
	zin, err := engine.Build(zero, noHolidayDir(t))
	if err != nil {
		t.Fatal(err)
	}
	type tc struct {
		name   string
		in     *pricing.Instrument
		run    func(*pricing.Instrument) (pricing.Result, error)
		method string
		seller int
	}
	cases := []tc{
		{"street", sebi, func(in *pricing.Instrument) (pricing.Result, error) { return in.Price(d(t, "2022-03-17"), 0.0812) }, "street", 0},
		{"money market", sebi, func(in *pricing.Instrument) (pricing.Result, error) { return in.Price(d(t, "2025-06-16"), 0.0812) }, "money market", 0},
		{"curve", sebi, func(in *pricing.Instrument) (pricing.Result, error) { return in.PriceCurve(d(t, "2025-03-03"), c) }, "zero curve SAMPLE-INR-ZERO-SYNTHETIC", 0},
		{"ex-interest", sebi, func(in *pricing.Instrument) (pricing.Result, error) { return in.Price(d(t, "2024-12-05"), 0.0812) }, "street", 1},
		{"amortising", amortising(t), func(in *pricing.Instrument) (pricing.Result, error) { return in.Price(d(t, "2026-03-01"), 0.0812) }, "street", 0},
		{"zero coupon", zin, func(in *pricing.Instrument) (pricing.Result, error) { return in.Price(d(t, "2024-08-19"), 0.0812) }, "street", 0},
		{"G-Sec from price", load(t, "rbi-gsec-8.83-2023.json"), func(in *pricing.Instrument) (pricing.Result, error) { return in.Yield(d(t, "2014-01-30"), 100.5) }, "street", 0},
	}
	for _, c := range cases {
		r, err := c.run(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		e, err := c.in.Explain(r)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var sum float64
		seller := 0
		for _, row := range e.Rows {
			sum += row.PV
			if row.ToSeller {
				seller++
				if row.PV != 0 {
					t.Errorf("%s: seller's row has PV %v", c.name, row.PV)
				}
			}
		}
		if math.Abs(sum-r.Dirty) > 1e-12 || math.Abs(e.SumPV-r.Dirty) > 1e-12 {
			t.Errorf("%s: rows sum to %.15f, dirty %.15f", c.name, sum, r.Dirty)
		}
		if e.Method != c.method || seller != c.seller {
			t.Errorf("%s: method %q, %d seller rows", c.name, e.Method, seller)
		}
		if e.RoundingResidual > 2 || e.RoundingResidual < -2 {
			t.Errorf("%s: rounding residual %v", c.name, e.RoundingResidual)
		}
	}
}

// Invariant 11: the same input gives byte-identical output.
func TestExplainJSONDeterministic(t *testing.T) {
	var outs [][]byte
	for i := 0; i < 3; i++ {
		in := load(t, "sample-callable.json")
		r, err := in.Yield(d(t, "2025-03-03"), 103.25)
		if err != nil {
			t.Fatal(err)
		}
		e, err := in.Explain(r)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		outs = append(outs, b)
	}
	if !bytes.Equal(outs[0], outs[1]) || !bytes.Equal(outs[1], outs[2]) {
		t.Error("JSON differs between identical runs")
	}
	var back map[string]any
	if err := json.Unmarshal(outs[0], &back); err != nil {
		t.Fatalf("not valid JSON: %v", err)
	}
	if back["settlement"] != "2025-03-03" || back["published"].(map[string]any)["clean"].(float64) != 103.25 {
		t.Errorf("unexpected JSON fields: %v %v", back["settlement"], back["published"])
	}
}
