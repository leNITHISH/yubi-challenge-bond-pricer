// Command bondpricer is the CLI entry point. It parses arguments, calls the
// engine and prints results; all pricing logic lives in the packages under src/.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"text/tabwriter"
	"time"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/batch"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/curve"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/elasticity"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/money"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/server"
)

const usage = `usage: bondpricer <command> [flags]

commands:
  price     price a bond from a yield, or solve the yield from a clean price
            -bond FILE -settle YYYY-MM-DD (-yield PCT | -clean PRICE | -curve FILE) [-calendars DIR]
  risk      duration, convexity, DV01 and parallel rate shocks; same flags as price
  explain   every cash flow with dates, day-count fraction, discount factor and PV,
            adding up to the dirty price; same flags as price, plus -json
  batch     price a portfolio CSV (bond,settle,yield_pct,clean) in parallel
            -in FILE [-workers N] [-calendars DIR]
  elasticity  log-log price elasticity of demand from (price, quantity) data
            -data FILE
  serve     web UI and JSON API  [-addr 127.0.0.1:8080] [-data DIR]
  version   print the version and exit
`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "bondpricer:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("no command\n\n" + usage)
	}
	switch args[0] {
	case "version":
		fmt.Fprintln(out, "bondpricer 0.1.0")
		return nil
	case "price":
		return price(args[1:], out)
	case "risk":
		return risk(args[1:], out)
	case "explain":
		return explain(args[1:], out)
	case "batch":
		return runBatch(args[1:], out)
	case "elasticity":
		return runElasticity(args[1:], out)
	case "serve":
		return serve(args[1:], out)
	}
	return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
}

// request is the parsed -bond/-settle/-yield/-clean/-curve flags.
type request struct {
	in       *pricing.Instrument
	settle   date.Date
	hasYield bool
	yield    float64 // decimal
	clean    float64
	curve    *curve.Curve // set when valuing on a zero curve
	json     bool
}

func parse(name string, args []string) (request, error) {
	var rq request
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	bondPath := fs.String("bond", "", "term sheet JSON file")
	calDir := fs.String("calendars", "data/calendars", "directory of calendar files")
	settleStr := fs.String("settle", "", "settlement date YYYY-MM-DD")
	yieldPct := fs.Float64("yield", 0, "yield in percent, e.g. 8.95")
	clean := fs.Float64("clean", 0, "clean price per 100 face")
	curvePath := fs.String("curve", "", "zero curve JSON file")
	asJSON := fs.Bool("json", false, "explain only: print JSON")
	if err := fs.Parse(args); err != nil {
		return rq, err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if *bondPath == "" || *settleStr == "" {
		return rq, fmt.Errorf("%s needs -bond and -settle", name)
	}
	if n := btoi(set["yield"]) + btoi(set["clean"]) + btoi(set["curve"]); n != 1 {
		return rq, fmt.Errorf("%s needs exactly one of -yield, -clean or -curve", name)
	}
	var err error
	if set["curve"] {
		if rq.curve, err = curve.Load(*curvePath); err != nil {
			return rq, err
		}
	}
	if rq.settle, err = date.Parse(*settleStr); err != nil {
		return rq, err
	}
	if rq.in, err = engine.Load(*bondPath, *calDir); err != nil {
		return rq, err
	}
	if *asJSON && name != "explain" {
		return rq, fmt.Errorf("-json is only for explain")
	}
	rq.hasYield, rq.yield, rq.clean, rq.json = set["yield"], *yieldPct/100, *clean, *asJSON
	return rq, nil
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// value prices rq.in from whichever input was given.
func (rq request) value() (pricing.Result, error) {
	switch {
	case rq.hasYield:
		return rq.in.Price(rq.settle, rq.yield)
	case rq.curve != nil:
		return rq.in.PriceCurve(rq.settle, rq.curve)
	}
	return rq.in.Yield(rq.settle, rq.clean)
}

// worst runs yield-to-worst from a price, or price-to-worst from a yield.
func (rq request) worst(r pricing.Result) ([]pricing.Scenario, int, error) {
	if rq.hasYield {
		return rq.in.PriceToWorst(rq.settle, rq.yield)
	}
	return rq.in.YieldToWorst(rq.settle, r.Clean)
}

func risk(args []string, out io.Writer) error {
	rq, err := parse("risk", args)
	if err != nil {
		return err
	}
	r, err := rq.value()
	if err != nil {
		return err
	}
	rk, err := rq.in.Risk(rq.settle, r.Yield, pricing.DefaultShocksBp)
	if err != nil {
		return err
	}
	if err := riskReport(out, "to maturity", rq.in, rk); err != nil {
		return err
	}
	if len(rq.in.Bond.Calls) == 0 {
		return nil
	}
	list, worst, err := rq.worst(r)
	if err != nil {
		return err
	}
	w := list[worst]
	if w.Err != nil {
		fmt.Fprintf(out, "  worst case is the %s on %v: yield below %v%%, outside the solver's range, so no risk to worst\n",
			w.Label, w.Date, pricing.YieldLoPct)
		return nil
	}
	if w.Label == "maturity" {
		fmt.Fprintln(out, "  worst case is maturity: risk above applies")
		return nil
	}
	rk, err = w.Truncated.Risk(rq.settle, w.Result.Yield, pricing.DefaultShocksBp)
	if err != nil {
		return err
	}
	return riskReport(out, fmt.Sprintf("to worst (call %v at %.4f)", w.Date, w.PricePct), w.Truncated, rk)
}

func riskReport(out io.Writer, label string, in *pricing.Instrument, rk pricing.Risk) error {
	p, err := rk.Result.Publish()
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s risk %s, settles %v, yield %s%%, dirty %s\n", in.Bond.ID, label, rk.Result.Settlement, p.YieldPct, p.Dirty)
	fmt.Fprintf(out, "  Macaulay %.4f years  modified %.4f  convexity %.4f  DV01 %.6f per 100\n",
		rk.Macaulay, rk.Modified, rk.Convexity, rk.DV01)
	fmt.Fprintf(out, "  price elasticity to yield %.4f (-modified x yield: a 1%% relative rise in yield moves price %.4f%%)\n",
		elasticity.ToYield(rk.Modified, rk.Result.Yield), elasticity.ToYield(rk.Modified, rk.Result.Yield))
	if rk.Result.MoneyMarket {
		fmt.Fprintln(out, "  (money-market formula: modified duration = t/(1+yt))")
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "  shift bp\tyield %\tfull reprice\tduration est\terror\tdur+convexity est\terror\t")
	for _, s := range rk.Shocks {
		fmt.Fprintf(tw, "  %+.0f\t%.4f\t%.4f\t%.4f\t%+.4f\t%.4f\t%+.4f\t\n", s.ShiftBp, s.Yield*100, s.Full,
			s.DurationEst, s.DurationEst-s.Full, s.DurConvEst, s.DurConvEst-s.Full)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if len(rk.SkippedBp) > 0 {
		fmt.Fprintf(out, "  shifts %v bp skipped: the yield would leave (%v%%, %v%%)\n", rk.SkippedBp, pricing.YieldLoPct, pricing.YieldHiPct)
	}
	fmt.Fprintln(out)
	return nil
}

func serve(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "listen address (localhost only by default)")
	data := fs.String("data", "data", "data directory (bonds/, calendars/, curves/)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	h, err := server.New(server.Config{DataDir: *data})
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: *addr, Handler: h, ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: 30 * time.Second}
	fmt.Fprintf(out, "serving on http://%s (Ctrl-C to stop)\n", *addr)
	return srv.ListenAndServe()
}

func runElasticity(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("elasticity", flag.ContinueOnError)
	data := fs.String("data", "", "demand data set JSON (name, source, points_csv)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *data == "" {
		return errors.New("elasticity needs -data")
	}
	name, source, pts, err := elasticity.Load(*data)
	if err != nil {
		return err
	}
	f, err := elasticity.LogLog(pts)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s (%s)\n", name, source)
	fmt.Fprintf(out, "  ln Q = %.4f %+.4f x ln P   n = %d   R^2 = %.4f\n", f.Intercept, f.Slope, f.N, f.R2)
	fmt.Fprintf(out, "  price elasticity of demand %.4f: a 1%% higher price changes quantity demanded by about %.2f%%\n\n", f.Slope, f.Slope)
	return nil
}

func runBatch(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("batch", flag.ContinueOnError)
	in := fs.String("in", "", "portfolio CSV: bond,settle,yield_pct,clean")
	calDir := fs.String("calendars", "data/calendars", "directory of calendar files")
	workers := fs.Int("workers", 0, "worker goroutines (0 = one per usable CPU)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *in == "" {
		return errors.New("batch needs -in")
	}
	if *workers < 0 {
		return errors.New("batch -workers must be 0 or more")
	}
	jobs, err := batch.Load(*in, *calDir)
	if err != nil {
		return err
	}
	return batch.WriteCSV(out, batch.Run(jobs, *workers))
}

func explain(args []string, out io.Writer) error {
	rq, err := parse("explain", args)
	if err != nil {
		return err
	}
	r, err := rq.value()
	if err != nil {
		return err
	}
	e, err := rq.in.Explain(r)
	if err != nil {
		return err
	}
	if rq.json {
		b, err := json.MarshalIndent(e, "", "  ")
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(out, "%s\n", b)
		return err
	}
	p := e.Published
	fmt.Fprintf(out, "%s  settles %v  method: %s  yield %s%%\n", e.BondID, e.Settlement, e.Method, p.YieldPct)
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintf(tw, "  kind\tdue\tpaid\tday-count fraction\tamount\texponent (%s)\tdiscount factor\tPV/100\t\n", e.ExponentUnit)
	for _, row := range e.Rows {
		if row.ToSeller {
			fmt.Fprintf(tw, "  %s\t%v\t%v\t%.6f\t%.4f\tto seller (ex-interest)\t\t0\t\n", row.Kind, row.Due, row.Paid, row.DayCountFraction, row.Amount)
			continue
		}
		fmt.Fprintf(tw, "  %s\t%v\t%v\t%.6f\t%.4f\t%.6f\t%.8f\t%.6f\t\n", row.Kind, row.Due, row.Paid, row.DayCountFraction,
			row.Amount, row.Exponent, row.DF, row.PV)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(out, "  sum of PVs %.10f = dirty %.10f\n", e.SumPV, e.Dirty)
	fmt.Fprintf(out, "  published: clean %s + accrued %s = dirty %s; rounded sum of PVs %s (difference %s)\n",
		p.Clean, p.Accrued, p.Dirty, e.SumPVRounded, e.RoundingResidual)
	for _, w := range e.Warnings {
		fmt.Fprintln(out, "  warning:", w)
	}
	fmt.Fprintln(out)
	return nil
}

func price(args []string, out io.Writer) error {
	rq, err := parse("price", args)
	if err != nil {
		return err
	}
	r, err := rq.value()
	if err != nil {
		return err
	}
	if err := report(out, rq.in, r); err != nil {
		return err
	}
	if len(rq.in.Bond.Calls) == 0 {
		return nil
	}
	list, worst, err := rq.worst(r)
	if err != nil {
		return err
	}
	return scenarios(out, list, worst)
}

func scenarios(out io.Writer, list []pricing.Scenario, worst int) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "  redeemed\ton\tat\tyield %\tclean\t\t")
	for i, s := range list {
		mark := ""
		if i == worst {
			mark = "<- worst"
		}
		if s.Err != nil { // no yield in the solver's range (see YieldToWorst)
			bound := fmt.Sprintf("above %v", pricing.YieldHiPct)
			if s.BelowRange {
				bound = fmt.Sprintf("below %v", pricing.YieldLoPct)
			}
			fmt.Fprintf(tw, "  %s\t%v\t%.4f\t%s\t\t%s\t\n", s.Label, s.Date, s.PricePct, bound, mark)
			continue
		}
		p, err := s.Result.Publish()
		if err != nil {
			return err
		}
		fmt.Fprintf(tw, "  %s\t%v\t%.4f\t%s\t%s\t%s\t\n", s.Label, s.Date, s.PricePct, p.YieldPct, p.Clean, mark)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(out)
	return nil
}

func report(out io.Writer, in *pricing.Instrument, r pricing.Result) error {
	p, err := r.Publish()
	if err != nil {
		return err
	}
	b := in.Bond
	fmt.Fprintf(out, "%s  %v%%  %s  matures %v  settles %v\n", b.ID, b.CouponPct, b.DayCount, b.Maturity, r.Settlement)
	fmt.Fprintf(out, "  yield %s%%  clean %s  accrued %s  dirty %s  (per 100 of outstanding face)\n", p.YieldPct, p.Clean, p.Accrued, p.Dirty)
	if r.MoneyMarket {
		fmt.Fprintln(out, "  valued with the money-market formula: one payment left, under a year away")
	}
	if r.ExInterest {
		fmt.Fprintln(out, "  ex-interest: settlement is after the next coupon's record date; the seller keeps that coupon")
	}
	if r.Curve != "" {
		fmt.Fprintf(out, "  valued on zero curve %s (discounted to payment dates); implied yield above\n", r.Curve)
	}
	if r.Iterations > 0 {
		fmt.Fprintf(out, "  yield solved in %d iterations\n", r.Iterations)
	}
	for _, w := range r.Warnings {
		fmt.Fprintln(out, "  warning:", w)
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "  kind\tdue\tpaid\tamount\tperiods\tdiscount\tPV/100\t")
	for _, row := range r.Rows {
		pv, err := money.RoundPer100(row.PV)
		if err != nil {
			return err
		}
		fmt.Fprintf(tw, "  %s\t%v\t%v\t%.4f\t%.6f\t%.8f\t%s\t\n",
			row.Flow.Kind, row.Flow.Due, row.Flow.Pay, row.Flow.Amount, row.Periods, row.DF, pv)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(out)
	return nil
}
