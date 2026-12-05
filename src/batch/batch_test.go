package batch

import (
	"bytes"
	"strings"
	"testing"
)

const sample = "../../data/batch/sample-portfolio.csv"
const calendars = "../../data/calendars"

// Invariant 11 and D16: the output is byte-identical whatever the number of
// workers, and rows stay in input order. Run under -race.
func TestWorkersDoNotChangeOutput(t *testing.T) {
	jobs, err := Load(sample, calendars)
	if err != nil {
		t.Fatal(err)
	}
	// Repeat the portfolio so several chunks are in flight at once.
	var many []Job
	for i := 0; i < 40; i++ {
		many = append(many, jobs...)
	}
	var outs []string
	for _, w := range []int{1, 2, 4, 7} {
		var buf bytes.Buffer
		if err := WriteCSV(&buf, Run(many, w)); err != nil {
			t.Fatal(err)
		}
		outs = append(outs, buf.String())
	}
	for i := 1; i < len(outs); i++ {
		if outs[i] != outs[0] {
			t.Fatalf("output with worker setting %d differs from 1 worker", i)
		}
	}
}

// Good rows are priced; bad rows carry a clear error and do not stop the batch.
func TestRowErrorsAreReported(t *testing.T) {
	jobs, err := Load(sample, calendars)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := WriteCSV(&buf, Run(jobs, 0)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 10 {
		t.Fatalf("%d lines:\n%s", len(lines), buf.String())
	}
	for _, want := range []string{
		"2,IN-GSEC-8.83-2023,2014-01-30,8.7497,100.5000,1.5943,102.0943,", // RBI primer figures
		"9,SEBI-NCS-EXAMPLE-8.95-2025,,,,,,,,pricing: settlement 2019-01-01 is before issue date 2020-12-14",
		"10,,,,,,,,,bond: open",
	} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, buf.String())
		}
	}
}

func TestLoadRejectsBadHeader(t *testing.T) {
	if _, err := Load("../../data/bonds/sebi-ncs-example.json", calendars); err == nil {
		t.Error("a JSON file accepted as a batch CSV")
	}
}
