package main

import (
	"bytes"
	"strings"
	"testing"
)

// The CLI only parses flags and prints; these tests check the wiring.
func TestPriceCommand(t *testing.T) {
	var out bytes.Buffer
	err := run([]string{"price", "-bond", "../../data/bonds/rbi-gsec-8.83-2023.json",
		"-calendars", "../../data/calendars", "-settle", "2014-01-30", "-clean", "100.50"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"accrued 1.5943", "dirty 102.0943", "4.4150"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestPriceCommandErrors(t *testing.T) {
	base := []string{"price", "-bond", "../../data/bonds/rbi-gsec-8.83-2023.json", "-calendars", "../../data/calendars", "-settle", "2014-01-30"}
	for name, args := range map[string][]string{
		"no command":        {},
		"unknown command":   {"quote"},
		"neither":           base,
		"both":              append(append([]string{}, base...), "-yield", "8", "-clean", "100"),
		"bad date":          {"price", "-bond", "x.json", "-settle", "2014-02-30", "-yield", "8"},
		"missing bond file": {"price", "-bond", "nope.json", "-settle", "2014-01-30", "-yield", "8"},
	} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestRiskCommand(t *testing.T) {
	var out bytes.Buffer
	err := run([]string{"risk", "-bond", "../../data/bonds/sample-callable.json",
		"-calendars", "../../data/calendars", "-settle", "2025-03-03", "-clean", "103.25"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"risk to maturity", "risk to worst (call 2028-07-10", "DV01", "+200"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q", want)
		}
	}
}

func TestPriceOnCurve(t *testing.T) {
	var out bytes.Buffer
	err := run([]string{"price", "-bond", "../../data/bonds/sebi-ncs-example.json", "-calendars", "../../data/calendars",
		"-settle", "2025-03-03", "-curve", "../../data/curves/sample-inr-zero.json"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "valued on zero curve SAMPLE-INR-ZERO-SYNTHETIC") {
		t.Errorf("output:\n%s", out.String())
	}
	if err := run([]string{"price", "-bond", "x", "-settle", "2025-03-03", "-yield", "8", "-curve", "y"}, &bytes.Buffer{}); err == nil {
		t.Error("-yield with -curve accepted")
	}
}

func TestExplainCommand(t *testing.T) {
	var out bytes.Buffer
	args := []string{"explain", "-bond", "../../data/bonds/sebi-ncs-example.json", "-calendars", "../../data/calendars",
		"-settle", "2024-12-05", "-yield", "8.12"}
	if err := run(args, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"to seller (ex-interest)", "sum of PVs 100.5743981892 = dirty 100.5743981892", "difference 0.0000"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	if err := run(append(args, "-json"), &out); err != nil || !strings.Contains(out.String(), `"to_seller": true`) {
		t.Errorf("json: %v\n%s", err, out.String())
	}
	if err := run([]string{"price", "-bond", "x", "-settle", "2024-12-05", "-yield", "8", "-json"}, &bytes.Buffer{}); err == nil {
		t.Error("-json accepted on price")
	}
}

func TestBatchCommand(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"batch", "-in", "../../data/batch/sample-portfolio.csv", "-calendars", "../../data/calendars"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "IN-GSEC-8.83-2023,2014-01-30,8.7497,100.5000,1.5943,102.0943") {
		t.Errorf("output:\n%s", out.String())
	}
	if err := run([]string{"batch"}, &bytes.Buffer{}); err == nil {
		t.Error("batch without -in accepted")
	}
}

func TestElasticityCommand(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"elasticity", "-data", "../../data/demand/synthetic-demand.json"}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "SYNTHETIC-DEMAND") || !strings.Contains(out.String(), "n = 41") {
		t.Errorf("output:\n%s", out.String())
	}
}
