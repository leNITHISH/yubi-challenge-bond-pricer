// Command bondpricer is the CLI entry point. It parses arguments, calls the
// engine and prints results; all pricing logic lives in the packages under src/.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/engine"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/money"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/pricing"
)

const usage = `usage: bondpricer <command> [flags]

commands:
  price     price a bond from a yield, or solve the yield from a clean price
            -bond FILE -settle YYYY-MM-DD (-yield PCT | -clean PRICE) [-calendars DIR]
  risk      duration, convexity, DV01 and parallel rate shocks; same flags as price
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
	}
	return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
}

// request is the parsed -bond/-settle/-yield/-clean flags.
type request struct {
	in       *pricing.Instrument
	settle   date.Date
	hasYield bool
	yield    float64 // decimal
	clean    float64
}

func parse(name string, args []string) (request, error) {
	var rq request
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	bondPath := fs.String("bond", "", "term sheet JSON file")
	calDir := fs.String("calendars", "data/calendars", "directory of calendar files")
	settleStr := fs.String("settle", "", "settlement date YYYY-MM-DD")
	yieldPct := fs.Float64("yield", 0, "yield in percent, e.g. 8.95")
	clean := fs.Float64("clean", 0, "clean price per 100 face")
	if err := fs.Parse(args); err != nil {
		return rq, err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if *bondPath == "" || *settleStr == "" {
		return rq, fmt.Errorf("%s needs -bond and -settle", name)
	}
	if set["yield"] == set["clean"] {
		return rq, fmt.Errorf("%s needs exactly one of -yield or -clean", name)
	}
	var err error
	if rq.settle, err = date.Parse(*settleStr); err != nil {
		return rq, err
	}
	if rq.in, err = engine.Load(*bondPath, *calDir); err != nil {
		return rq, err
	}
	rq.hasYield, rq.yield, rq.clean = set["yield"], *yieldPct/100, *clean
	return rq, nil
}

// yieldOf returns the yield to use: given, or solved from the clean price.
func (rq request) yieldOf(in *pricing.Instrument) (float64, error) {
	if rq.hasYield {
		return rq.yield, nil
	}
	r, err := in.Yield(rq.settle, rq.clean)
	return r.Yield, err
}

func risk(args []string, out io.Writer) error {
	rq, err := parse("risk", args)
	if err != nil {
		return err
	}
	y, err := rq.yieldOf(rq.in)
	if err != nil {
		return err
	}
	rk, err := rq.in.Risk(rq.settle, y, pricing.DefaultShocksBp)
	if err != nil {
		return err
	}
	if err := riskReport(out, "to maturity", rq.in, rk); err != nil {
		return err
	}
	if len(rq.in.Bond.Calls) == 0 {
		return nil
	}
	var list []pricing.Scenario
	var worst int
	if rq.hasYield {
		list, worst, err = rq.in.PriceToWorst(rq.settle, rq.yield)
	} else {
		list, worst, err = rq.in.YieldToWorst(rq.settle, rq.clean)
	}
	if err != nil {
		return err
	}
	w := list[worst]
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
	fmt.Fprintln(out)
	return nil
}

func price(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("price", flag.ContinueOnError)
	bondPath := fs.String("bond", "", "term sheet JSON file")
	calDir := fs.String("calendars", "data/calendars", "directory of calendar files")
	settleStr := fs.String("settle", "", "settlement date YYYY-MM-DD")
	yieldPct := fs.Float64("yield", 0, "yield in percent, e.g. 8.95")
	clean := fs.Float64("clean", 0, "clean price per 100 face")
	if err := fs.Parse(args); err != nil {
		return err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if *bondPath == "" || *settleStr == "" {
		return errors.New("price needs -bond and -settle")
	}
	if set["yield"] == set["clean"] {
		return errors.New("price needs exactly one of -yield or -clean")
	}
	settle, err := date.Parse(*settleStr)
	if err != nil {
		return err
	}
	in, err := engine.Load(*bondPath, *calDir)
	if err != nil {
		return err
	}
	var r pricing.Result
	if set["yield"] {
		r, err = in.Price(settle, *yieldPct/100)
	} else {
		r, err = in.Yield(settle, *clean)
	}
	if err != nil {
		return err
	}
	if err := report(out, in, r); err != nil {
		return err
	}
	if len(in.Bond.Calls) == 0 {
		return nil
	}
	var list []pricing.Scenario
	var worst int
	if set["yield"] {
		list, worst, err = in.PriceToWorst(settle, *yieldPct/100)
	} else {
		list, worst, err = in.YieldToWorst(settle, *clean)
	}
	if err != nil {
		return err
	}
	return scenarios(out, list, worst)
}

func scenarios(out io.Writer, list []pricing.Scenario, worst int) error {
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(tw, "  redeemed\ton\tat\tyield %\tclean\t\t")
	for i, s := range list {
		p, err := s.Result.Publish()
		if err != nil {
			return err
		}
		mark := ""
		if i == worst {
			mark = "<- worst"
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
