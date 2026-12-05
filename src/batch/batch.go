// Package batch prices many bonds in parallel (decision D16): a fixed pool
// of workers (one per usable CPU by default) takes chunks of jobs from a
// shared counter and writes each result into its job's slot, so the output
// order never depends on scheduling. A bad row records its error and the
// rest of the batch carries on.
package batch

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
)

// Job is one valuation request: price from a yield, or yield from a clean price.
type Job struct {
	Line     int // input line number, for messages
	In       *pricing.Instrument
	Fast     *pricing.Fast // optimised pricer for In (D15)
	Settle   date.Date
	HasYield bool
	Yield    float64 // decimal
	Clean    float64
	Err      error // set when the input row itself was invalid
}

// Row is the outcome of one job.
type Row struct {
	Line     int
	BondID   string
	Settle   date.Date
	Result   pricing.Result
	Modified float64
	DV01     float64
	Err      error
	Warning  string // figures are valid but need a caveat (callable, unverified holidays)
}

// ChunkSize is how many jobs a worker takes at a time.
const ChunkSize = 64

// Run prices every job with the given number of workers (0 = GOMAXPROCS).
func Run(jobs []Job, workers int) []Row {
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	rows := make([]Row, len(jobs))
	var next atomic.Int64 // index of the next unclaimed chunk start
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				start := int(next.Add(ChunkSize)) - ChunkSize
				if start >= len(jobs) {
					return
				}
				for i := start; i < min(start+ChunkSize, len(jobs)); i++ {
					rows[i] = price(jobs[i]) // each index written by exactly one worker
				}
			}
		}()
	}
	wg.Wait()
	return rows
}

// price values one job on the fast path; duration and DV01 come from the
// derivative it returns (modified = -P'/P, DV01 = -P' x 1e-4).
func price(j Job) Row {
	row := Row{Line: j.Line, Settle: j.Settle, Err: j.Err}
	if j.Err != nil {
		return row
	}
	row.BondID = j.In.Bond.ID
	var q pricing.Quote
	var err error
	if j.HasYield {
		q, err = j.Fast.Price(j.Settle, j.Yield)
	} else {
		q, err = j.Fast.Yield(j.Settle, j.Clean)
	}
	if err != nil {
		row.Err = err
		return row
	}
	row.Result = pricing.Result{Settlement: j.Settle, Yield: q.Yield, Dirty: q.Dirty, Accrued: q.Accrued, Clean: q.Clean}
	row.Modified, row.DV01 = -q.D1/q.Dirty, -q.D1*1e-4
	var notes []string
	if len(j.In.Bond.Calls) > 0 {
		notes = append(notes, "callable: figures are to maturity (price command gives yield to worst)")
	}
	if q.Uncovered > 0 {
		notes = append(notes, fmt.Sprintf("%d payment date(s) decided without a holiday list (outside calendar range)", q.Uncovered))
	}
	row.Warning = strings.Join(notes, "; ")
	return row
}

// Load reads a batch file: CSV with header bond,settle,yield_pct,clean;
// bond paths are absolute or relative to the batch file; exactly one of yield_pct and
// clean per row. Each term sheet is loaded once however often it appears.
func Load(path, calendarDir string) ([]Job, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("batch: %w", err)
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = -1 // a row with the wrong field count becomes that row's error
	records, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("batch %s: %w", path, err)
	}
	if len(records) == 0 || len(records[0]) != 4 || records[0][0] != "bond" || records[0][1] != "settle" || records[0][2] != "yield_pct" || records[0][3] != "clean" {
		return nil, fmt.Errorf("batch %s: header must be bond,settle,yield_pct,clean", path)
	}
	type loaded struct {
		in   *pricing.Instrument
		fast *pricing.Fast
		err  error
	}
	cache := map[string]loaded{}
	var jobs []Job
	for i, rec := range records[1:] {
		j := Job{Line: i + 2}
		if len(rec) != 4 {
			j.Err = fmt.Errorf("row has %d fields, want 4 (bond,settle,yield_pct,clean)", len(rec))
			jobs = append(jobs, j)
			continue
		}
		bondPath := rec[0]
		if !filepath.IsAbs(bondPath) {
			bondPath = filepath.Join(filepath.Dir(path), bondPath)
		}
		l, ok := cache[bondPath]
		if !ok {
			l.in, l.err = engine.Load(bondPath, calendarDir)
			if l.err == nil {
				l.fast, l.err = pricing.NewFast(l.in)
			}
			cache[bondPath] = l
		}
		j.In, j.Fast = l.in, l.fast
		switch {
		case l.err != nil:
			j.Err = l.err
		case (rec[2] == "") == (rec[3] == ""):
			j.Err = fmt.Errorf("give exactly one of yield_pct and clean")
		}
		if j.Err == nil {
			if j.Settle, err = date.Parse(rec[1]); err != nil {
				j.Err = err
			}
		}
		if j.Err == nil {
			if rec[2] != "" {
				var pct float64
				pct, j.Err = strconv.ParseFloat(rec[2], 64)
				j.HasYield, j.Yield = true, pct/100
			} else {
				j.Clean, j.Err = strconv.ParseFloat(rec[3], 64)
			}
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}

// WriteCSV writes rows in input order with figures at four decimals
// (DV01 and duration at six); failed rows carry their error message and
// valid rows that need a caveat carry a warning.
func WriteCSV(w io.Writer, rows []Row) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{"line", "bond", "settle", "yield_pct", "clean", "accrued", "dirty", "modified_duration", "dv01", "error", "warning"}); err != nil {
		return err
	}
	for _, r := range rows {
		rec := []string{strconv.Itoa(r.Line), r.BondID, "", "", "", "", "", "", "", "", r.Warning}
		if r.Err != nil {
			rec[9] = r.Err.Error()
		} else {
			p, err := r.Result.Publish()
			if err != nil {
				return err
			}
			rec[2], rec[3], rec[4], rec[5], rec[6] = r.Settle.String(), p.YieldPct.String(), p.Clean.String(), p.Accrued.String(), p.Dirty.String()
			rec[7], rec[8] = strconv.FormatFloat(r.Modified, 'f', 6, 64), strconv.FormatFloat(r.DV01, 'f', 6, 64)
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
