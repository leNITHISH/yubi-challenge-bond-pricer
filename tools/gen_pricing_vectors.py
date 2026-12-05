"""Generate price/yield reference vectors with QuantLib.

Usage (from the repo root):
    tools/.venv/bin/python -I tools/gen_pricing_vectors.py > tests/vectors/pricing.csv

No holidays (NullCalendar, Unadjusted payments), compounded yield at the
coupon frequency. Settlements are chosen with more than one payment date
left, because QuantLib has no money-market switch for the last period
(our D21); that case is tested by hand calculation instead.
Rows with a clean price and no yield ask QuantLib to solve for the yield.
"""

import csv
import sys

import QuantLib as ql

# id, issue, maturity, freq, eom, first_coupon, coupon_pct, day_count
BONDS = {
    "icma-semi-stub": ("2024-03-10", "2030-06-15", 2, False, "", 7.25, "ACT/ACT ICMA"),
    "icma-annual-long": ("2024-01-10", "2031-12-15", 1, False, "2024-12-15", 9.10, "ACT/ACT ICMA"),
    "icma-quarterly": ("2023-08-31", "2028-08-31", 4, True, "", 8.00, "ACT/ACT ICMA"),
    "gsec-8.83-2023": ("2013-11-25", "2023-11-25", 2, False, "", 8.83, "30E/360"),
    "rbi-box3-2y-8pc": ("2024-01-01", "2026-01-01", 2, False, "", 8.00, "30E/360"),
    "plan-2y-8pc": ("2024-01-15", "2026-01-15", 2, False, "", 8.00, "30E/360"),
}

# id, settle, yield (decimal) or "", clean or ""
POINTS = [
    ("icma-semi-stub", "2024-03-10", 0.0725, ""),
    ("icma-semi-stub", "2024-04-01", 0.0700, ""),
    ("icma-semi-stub", "2025-01-20", 0.0850, ""),
    ("icma-semi-stub", "2027-06-15", 0.1000, ""),
    ("icma-semi-stub", "2028-11-03", 0.0600, ""),
    ("icma-semi-stub", "2025-01-20", "", 98.75),
    ("icma-annual-long", "2024-06-30", 0.0910, ""),
    ("icma-annual-long", "2024-06-30", 0.0300, ""),
    ("icma-annual-long", "2029-02-28", 0.1250, ""),
    ("icma-annual-long", "2026-07-07", "", 104.2),
    ("icma-quarterly", "2025-02-27", 0.0780, ""),
    ("icma-quarterly", "2026-12-01", -0.0050, ""),
    ("icma-quarterly", "2025-02-27", "", 101.0),
    ("gsec-8.83-2023", "2014-01-30", "", 100.50),
    ("gsec-8.83-2023", "2014-01-30", 0.0900, ""),
    ("gsec-8.83-2023", "2019-08-31", 0.0650, ""),
    ("gsec-8.83-2023", "2016-02-29", 0.0750, ""),
    ("rbi-box3-2y-8pc", "2024-01-01", "", 102.0),
    ("plan-2y-8pc", "2024-01-15", 0.1000, ""),
    ("plan-2y-8pc", "2024-01-15", 0.1100, ""),
]


def qd(s):
    y, m, d = map(int, s.split("-"))
    return ql.Date(d, m, y)


def make(bid):
    issue, mat, freq, eom, first, cpn, dcname = BONDS[bid]
    tenor = ql.Period(12 // freq, ql.Months)
    if first:
        sched = ql.Schedule(qd(issue), qd(mat), tenor, ql.NullCalendar(), ql.Unadjusted, ql.Unadjusted,
                            ql.DateGeneration.Forward, eom, qd(first))
    else:
        sched = ql.Schedule(qd(issue), qd(mat), tenor, ql.NullCalendar(), ql.Unadjusted, ql.Unadjusted,
                            ql.DateGeneration.Backward, eom)
    if dcname == "30E/360":
        dc = ql.Thirty360(ql.Thirty360.European)
    else:
        dc = ql.ActualActual(ql.ActualActual.ISMA, sched)
    bond = ql.FixedRateBond(0, 100.0, sched, [cpn / 100], dc, ql.Unadjusted, 100.0, qd(issue))
    return bond, dc, {1: ql.Annual, 2: ql.Semiannual, 4: ql.Quarterly, 12: ql.Monthly}[freq]


def main():
    out = csv.writer(sys.stdout, lineterminator="\n")
    out.writerow(["bond", "issue", "maturity", "freq", "eom", "first_coupon", "coupon_pct", "day_count",
                  "settle", "yield", "clean", "dirty", "accrued", "solved_from_clean",
                  "macaulay", "modified", "convexity"])
    for bid, settle, y, clean in POINTS:
        bond, dc, freq = make(bid)
        s = qd(settle)
        solved = y == ""
        if solved:
            y = ql.BondFunctions.bondYield(bond, ql.BondPrice(clean, ql.BondPrice.Clean), dc,
                                           ql.Compounded, freq, s, 1e-14, 1000, 0.05)
        clean_px = ql.BondFunctions.cleanPrice(bond, y, dc, ql.Compounded, freq, s)
        accrued = ql.BondFunctions.accruedAmount(bond, s)
        dirty_px = clean_px + accrued  # this binding has no dirtyPrice(yield) overload
        mac = ql.BondFunctions.duration(bond, y, dc, ql.Compounded, freq, ql.Duration.Macaulay, s)
        mod = ql.BondFunctions.duration(bond, y, dc, ql.Compounded, freq, ql.Duration.Modified, s)
        cvx = ql.BondFunctions.convexity(bond, y, dc, ql.Compounded, freq, s)
        issue, mat, f, eom, first, cpn, dcname = BONDS[bid]
        out.writerow([bid, issue, mat, f, "true" if eom else "false", first, cpn, dcname, settle,
                      repr(y), repr(clean_px), repr(dirty_px), repr(accrued), "true" if solved else "false",
                      repr(mac), repr(mod), repr(cvx)])


if __name__ == "__main__":
    main()
