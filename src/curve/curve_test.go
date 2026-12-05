package curve

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, comp, nodes string) string {
	t.Helper()
	dir := t.TempDir()
	js := `{"name":"T","source":"test","as_of":"2025-03-03","compounding":"` + comp + `","day_count":"ACT/365F","nodes_csv":"n.csv"}`
	if err := os.WriteFile(filepath.Join(dir, "c.json"), []byte(js), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "n.csv"), []byte(nodes), 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "c.json")
}

const twoNodes = "years,zero_pct\n1,6\n3,7\n"

// Hand calculations: nodes 1y 6%, 3y 7%. At 2y the zero rate is halfway, 6.5%.
//
//	annual:     DF(2) = 1.065^-2      = 0.8816592827701736
//	semiannual: DF(2) = 1.0325^-4     = 0.8799130498218871
//	continuous: DF(2) = e^-0.13       = 0.8780954309205613
//	flat beyond the last node:  DF(5)   = 1.07^-5  = 0.7129861794836683
//	flat before the first node: DF(0.5) = 1.06^-0.5 = 0.9712858623572641
func TestInterpolationAndCompounding(t *testing.T) {
	for comp, want := range map[string]float64{"annual": 0.8816592827701736, "semiannual": 0.8799130498218871,
		"continuous": 0.8780954309205613} {
		c, err := Load(write(t, comp, twoNodes))
		if err != nil {
			t.Fatal(err)
		}
		if z, ex := c.Zero(2); math.Abs(z-0.065) > 1e-15 || ex {
			t.Errorf("%s: zero(2) = %v extrapolated %v", comp, z, ex)
		}
		if df, _ := c.DF(2); math.Abs(df-want) > 1e-15 {
			t.Errorf("%s: DF(2) = %.16f, want %.16f", comp, df, want)
		}
	}
	c, err := Load(write(t, "annual", twoNodes))
	if err != nil {
		t.Fatal(err)
	}
	if df, ex := c.DF(5); math.Abs(df-0.7129861794836683) > 1e-15 || !ex {
		t.Errorf("DF(5) = %v extrapolated %v", df, ex)
	}
	if df, ex := c.DF(0.5); math.Abs(df-0.9712858623572641) > 1e-15 || !ex {
		t.Errorf("DF(0.5) = %v extrapolated %v", df, ex)
	}
	if _, ex := c.Zero(3); ex {
		t.Error("the last node itself is not extrapolation")
	}
}

func TestLoadRejects(t *testing.T) {
	for name, tc := range map[string][2]string{
		"one node":       {"annual", "years,zero_pct\n1,6\n"},
		"not increasing": {"annual", "years,zero_pct\n3,6\n1,7\n"},
		"bad header":     {"annual", "tenor,rate\n1,6\n3,7\n"},
		"negative time":  {"annual", "years,zero_pct\n-1,6\n3,7\n"},
		"absurd rate":    {"annual", "years,zero_pct\n1,600\n3,7\n"},
		"not a number":   {"annual", "years,zero_pct\n1,abc\n3,7\n"},
		"compounding":    {"quarterly", twoNodes},
	} {
		if _, err := Load(write(t, tc[0], tc[1])); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p := write(t, "annual", twoNodes)
	raw, _ := os.ReadFile(p)
	os.WriteFile(p, []byte(strings.Replace(string(raw), `"ACT/365F"`, `"ACT/360"`, 1)), 0o644)
	if _, err := Load(p); err == nil {
		t.Error("day count ACT/360 accepted")
	}
}
