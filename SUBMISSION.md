# Submission

**Submission Header:** Problem 1 – High-Precision Bond Pricing Engine
**Candidate Name:** Nithish Siva Kumar
**Institution & Roll Identifier:** VIT Chennai | 23BCE1230 (NEO ID N3F0X8N2)
**GitHub Repository Link:** https://github.com/leNITHISH/yubi-challenge-bond-pricer
**Target Commit Hash:** 6ab6019b6ac1c34e58de7acdf6a83c6ec30c9841

## 1. Problem Definition

From a term sheet, settlement date and a yield, price or zero curve, produce what a desk quotes: cash flows, accrued, clean and dirty price, yield, risk; plus price elasticity of demand. The hard part is getting Indian conventions right (SEBI leap-year Actual/Actual, G-Sec 30E/360, holiday rules, record dates), deterministically and fast.

## 2. Solution Approach with Use Case

1. Write a JSON term sheet; every field affecting a cash flow is required.
2. `bondpricer price -bond ncd.json -settle 2025-03-03 -clean 103.25` gives yield, accrued, dirty and yield to worst.
3. `explain` lists each cash flow's PV, summing to dirty; `risk` adds duration, convexity, DV01, rate shocks.
4. `batch` prices a portfolio CSV in parallel; bad rows report errors, the rest still price.

Trade-offs: no silent defaults, since a defaulted holiday rule is an unnoticed wrong price. Calls are yield-to-worst scenarios, as desks quote, not an option model needing unsourced volatility. Unpublished rules are documented assumptions.

## 3. User Interface Design

One Svelte page embedded in the binary (`bondpricer serve`): paste or pick a term sheet, see figures, cash-flow, risk and call tables. It only calls `/api/value`, so CLI and UI cannot disagree.

## 4. System Architecture & Technical Approach

Standard-library Go: date, daycount, calendar, bond, schedule, cashflow and pricing packages, plus curve, batch, server.

- Price = Σ CF/(1+y/f)^n, n in coupon periods to each scheduled due date (SEBI RFQ circular); a final period under a year uses simple yield (FIMMDA 6.9.1(c)).
- Yield: Newton with analytic derivative, bisection fallback in (−50%, 100%). Risk from analytic derivatives.
- Dates are int32 day numbers; published prices and paise are int64; float64 only inside discounting.
- Profiling showed 82.5% of time recounting coupon periods (O(N²)). The fast path precomputes cumulative periods, multiplies discount factors and allocates nothing; the simple pricer stays as its test oracle.
- Batch: a goroutine per CPU claims chunks of 64 via an atomic counter and writes results by index, so order never depends on scheduling.

## 5. Invariants, Concurrency & Edge Conditions

Tested invariants: price/yield round trip; dirty = clean + accrued; price falls as yield rises; explain PVs sum to dirty; fast path equals reference within 1e-9; analytic DV01 and convexity match bump-and-reprice; batch output byte-identical for 1, 2, 4 or 7 workers; bad input errors, never NaN. Round trip and fast path are fuzzed; tests run under `-race`.

Edge cases: leap years, holidays, ex-interest window, settlement a day before maturity, stubs, month ends, amortisation, expired calls.

Expected values come only from RBI, SEBI and FIMMDA examples, hand calculations, or QuantLib 1.44 (1,064 day-count cases, 71 schedule rows, 20 bonds).

## 6. Empirical Benchmarks & Performance Metrics

Intel i3-4005U (2 cores/4 threads, no turbo), Linux 7.3, Go 1.27.4, `GOAMD64=v1`, AC power, commit 3bac868. `make bench`: 10 runs, benchstat medians; 95% intervals ±3% except 30y p99 (±17%). Raw data: `tests/benchmarks/`.

| One call, 1 CPU | Reference | Fast | Fast p50 / p99* |
|---|---|---|---|
| Price, 10y semi 30E/360 | 17.6 µs | 0.79 µs | 0.78 / 1.42 µs |
| Price, 30y monthly | 1,080 µs | 4.28 µs | 4.09 / 8.42 µs |
| Yield, 30y monthly | 1,531 µs | 30.8 µs | 30.7 / 60.2 µs |

Fast path allocates nothing. Batch: 463k bonds/s (1 worker), 892k (2), 1.01M (4). Cold `make run` 29.8 s; cold Docker build 152 s.

*Per-call times of 100-call batches.

## 7. Trade-Off Analysis & Scalability Limits

- float64 maths, integer published values: fast and exact at four decimals; last bits may differ across CPU types (`math.Exp` picks FMA at run time).

At 10×:
- **Many distinct bonds:** loading is serial and re-reads the calendar per term sheet (~300 µs vs 0.6–4 µs to price). Fix: cache calendars, load in parallel.
- **Huge portfolios:** the whole CSV and all results sit in memory. Fix: stream rows through a bounded, order-preserving window.
- **API rate:** every request rebuilds its instrument. Fix: cache instruments by term-sheet hash.
- **Cores:** pricing parallelises cleanly; beyond one machine, shard by bond.

## 8. AI Assistance Audit Log

Tools: Claude Code (Anthropic Claude models). I logged every AI mistake; three, with fix commits:

- **Scaling bug:** callable prices were scaled by principal still owed, which includes the call premium (~1% error). Caught in review; fixed (9443c3f).
- **Overclaim:** README said `GOAMD64=v1` gives identical results on any amd64 CPU; `math.Exp` still picks FMA at run time. Narrowed (741a396).
- **Untested Dockerfile:** cold build took 236 s, over budget; a pinned Alpine base gives 152 s (3bac868).
