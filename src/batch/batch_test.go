package batch

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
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

// Batch figures (fast path) agree with the reference pricer to the
// published 4 decimals on every row of the sample portfolio.
func TestBatchMatchesReference(t *testing.T) {
	jobs, err := Load(sample, calendars)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range Run(jobs, 2) {
		j := jobs[i]
		if r.Err != nil {
			continue
		}
		var ref pricing.Result
		if j.HasYield {
			ref, err = j.In.Price(j.Settle, j.Yield)
		} else {
			ref, err = j.In.Yield(j.Settle, j.Clean)
		}
		if err != nil {
			t.Fatal(err)
		}
		a, _ := r.Result.Publish()
		b, _ := ref.Publish()
		if a != b {
			t.Errorf("line %d: batch %+v, reference %+v", r.Line, a, b)
		}
	}
}

// Throughput over a synthetic universe at 1, 2 and 4 workers.
func BenchmarkBatch(b *testing.B) {
	jobs, err := Load(sample, calendars)
	if err != nil {
		b.Fatal(err)
	}
	var good []Job
	for _, j := range jobs {
		if j.Err == nil {
			good = append(good, j)
		}
	}
	var many []Job
	for len(many) < 10000 {
		many = append(many, good...)
	}
	for _, w := range []int{1, 2, 4} {
		b.Run(fmt.Sprintf("workers=%d", w), func(b *testing.B) {
			for b.Loop() {
				Run(many, w)
			}
			b.ReportMetric(float64(len(many))*float64(b.N)/b.Elapsed().Seconds(), "bonds/s")
		})
	}
}
