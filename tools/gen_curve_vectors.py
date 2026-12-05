"""Generate zero-curve pricing reference vectors with QuantLib.

Usage (from the repo root):
    tools/.venv/bin/python -I tools/gen_curve_vectors.py tests/vectors

Writes three files into the given directory:
    curve-continuous.json / curve-continuous.csv  the curve, in our data format
    curve_prices.csv                              QuantLib prices on that curve

The curve is synthetic. Rates are continuously compounded because QuantLib's
ZeroCurve converts other compoundings to continuous before interpolating,
while ours interpolates the quoted rate; with continuous rates both
interpolate the same quantity. Every cash flow lies inside the node range
(flat extrapolation is tested by hand calculation instead), settlement is
the curve date, and there are no holidays, so payment date = due date.
"""

import csv
import json
import os
import sys

import QuantLib as ql

AS_OF = (2025, 3, 3)
NODE_DAYS = [91, 182, 365, 730, 1095, 1826, 2557, 3652, 5479]
NODE_PCT = [6.40, 6.45, 6.55, 6.70, 6.80, 6.95, 7.05, 7.15, 7.20]

# id, issue, maturity, freq, coupon_pct, day_count
BONDS = [
    ("icma-semi-stub", "2024-03-10", "2030-06-15", 2, 7.25, "ACT/ACT ICMA"),
    ("icma-annual", "2023-07-10", "2033-07-10", 1, 8.50, "ACT/ACT ICMA"),
    ("gsec-30e-2034", "2024-04-08", "2034-04-08", 2, 7.10, "30E/360"),
]


def qd(s):
    y, m, d = map(int, s.split("-"))
    return ql.Date(d, m, y)


def main():
    outdir = sys.argv[1]
    y, m, d = AS_OF
    asof = ql.Date(d, m, y)
    ql.Settings.instance().evaluationDate = asof
    iso = f"{y:04d}-{m:02d}-{d:02d}"

    with open(os.path.join(outdir, "curve-continuous.csv"), "w", newline="") as fh:
        w = csv.writer(fh, lineterminator="\n")
        w.writerow(["years", "zero_pct"])
        for days, pct in zip(NODE_DAYS, NODE_PCT):
            w.writerow([repr(days / 365), pct])
    with open(os.path.join(outdir, "curve-continuous.json"), "w") as fh:
        json.dump({"name": "TEST-CONTINUOUS", "description": "Synthetic test curve written by tools/gen_curve_vectors.py",
                   "source": "synthetic", "as_of": iso, "compounding": "continuous", "day_count": "ACT/365F",
                   "nodes_csv": "curve-continuous.csv"}, fh, indent=2)
        fh.write("\n")

    # QuantLib needs a node on the reference date; flat back to the first node
    # matches our flat extrapolation before it.
    dates = [asof] + [asof + n for n in NODE_DAYS]
    rates = [NODE_PCT[0] / 100] + [p / 100 for p in NODE_PCT]
    curve = ql.ZeroCurve(dates, rates, ql.Actual365Fixed(), ql.NullCalendar(), ql.Linear(), ql.Continuous)
    handle = ql.YieldTermStructureHandle(curve)

    out = csv.writer(open(os.path.join(outdir, "curve_prices.csv"), "w", newline=""), lineterminator="\n")
    out.writerow(["bond", "issue", "maturity", "freq", "coupon_pct", "day_count", "settle", "clean", "dirty", "accrued"])
    for bid, issue, mat, freq, cpn, dcname in BONDS:
        sched = ql.Schedule(qd(issue), qd(mat), ql.Period(12 // freq, ql.Months), ql.NullCalendar(),
                            ql.Unadjusted, ql.Unadjusted, ql.DateGeneration.Backward, False)
        dc = ql.Thirty360(ql.Thirty360.European) if dcname == "30E/360" else ql.ActualActual(ql.ActualActual.ISMA, sched)
        # Settlement on the curve date, and 7 days later (QuantLib then
        # values forward to settlement: NPV / DF(settlement)).
        for sdays in (0, 7):
            bond = ql.FixedRateBond(sdays, 100.0, sched, [cpn / 100], dc, ql.Unadjusted, 100.0, qd(issue))
            bond.setPricingEngine(ql.DiscountingBondEngine(handle))
            assert bond.maturityDate() <= dates[-1]
            sd = bond.settlementDate()
            out.writerow([bid, issue, mat, freq, cpn, dcname,
                          f"{sd.year():04d}-{sd.month():02d}-{sd.dayOfMonth():02d}",
                          repr(bond.cleanPrice()), repr(bond.dirtyPrice()), repr(bond.accruedAmount())])


if __name__ == "__main__":
    main()
