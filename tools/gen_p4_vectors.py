"""Generate amortising and callable reference vectors with QuantLib.

Usage (from the repo root):
    tools/.venv/bin/python -I tools/gen_p4_vectors.py > tests/vectors/p4.csv

Amortising: QuantLib AmortizingFixedRateBond; its prices are per 100 of the
notional outstanding at settlement, the same quotation our pricer uses.
Callable: yield to a call is the yield of a plain bond that matures on the
call date and repays the call price, so each call is a FixedRateBond with
that maturity and redemption. No holidays, compounded at coupon frequency.
"""

import csv
import sys

import QuantLib as ql


def qd(s):
    y, m, d = map(int, s.split("-"))
    return ql.Date(d, m, y)


FREQ = {1: ql.Annual, 2: ql.Semiannual, 4: ql.Quarterly, 12: ql.Monthly}

# Amortising: 9.25% half-yearly, 25% repaid Jan 2026, 25% Jan 2027, 50% at maturity Jan 2028.
AM_ISSUE, AM_MAT, AM_FREQ, AM_CPN = "2024-01-15", "2028-01-15", 2, 9.25
AM_NOTIONALS = [100, 100, 100, 100, 75, 75, 50, 50]
AM_POINTS = [("2024-05-10", 0.085, ""), ("2026-03-01", 0.095, ""), ("2027-06-20", 0.07, ""),
             ("2025-02-02", "", 99.5)]

# Callable: 8.5% annual, maturity 10 Jul 2033, calls 10 Jul 2028 at 101 and 10 Jul 2030 at 100.5.
CA_ISSUE, CA_MAT, CA_FREQ, CA_CPN = "2023-07-10", "2033-07-10", 1, 8.5
CA_ENDS = [("maturity", "2033-07-10", 100.0), ("call", "2028-07-10", 101.0), ("call", "2030-07-10", 100.5)]
CA_POINTS = [("2025-03-03", 103.25), ("2025-03-03", 97.0), ("2029-11-20", 101.8)]


def schedule(issue, end, freq):
    return ql.Schedule(qd(issue), qd(end), ql.Period(12 // freq, ql.Months), ql.NullCalendar(),
                       ql.Unadjusted, ql.Unadjusted, ql.DateGeneration.Backward, False)


def main():
    out = csv.writer(sys.stdout, lineterminator="\n")
    out.writerow(["case", "settle", "scenario", "end", "redemption", "yield", "clean", "accrued", "solved_from_clean"])

    sched = schedule(AM_ISSUE, AM_MAT, AM_FREQ)
    dc = ql.ActualActual(ql.ActualActual.ISMA, sched)
    am = ql.AmortizingFixedRateBond(0, AM_NOTIONALS, sched, [AM_CPN / 100], dc, ql.Unadjusted, qd(AM_ISSUE))
    for settle, y, clean in AM_POINTS:
        s = qd(settle)
        solved = y == ""
        if solved:
            y = ql.BondFunctions.bondYield(am, ql.BondPrice(clean, ql.BondPrice.Clean), dc, ql.Compounded,
                                           FREQ[AM_FREQ], s, 1e-14, 1000, 0.05)
        c = ql.BondFunctions.cleanPrice(am, y, dc, ql.Compounded, FREQ[AM_FREQ], s)
        a = ql.BondFunctions.accruedAmount(am, s)
        out.writerow(["amortising", settle, "maturity", AM_MAT, 100, repr(y), repr(c), repr(a),
                      "true" if solved else "false"])

    for settle, clean in CA_POINTS:
        for label, end, redemption in CA_ENDS:
            if qd(end) <= qd(settle):
                continue
            sched = schedule(CA_ISSUE, end, CA_FREQ)
            dc = ql.ActualActual(ql.ActualActual.ISMA, sched)
            b = ql.FixedRateBond(0, 100.0, sched, [CA_CPN / 100], dc, ql.Unadjusted, redemption, qd(CA_ISSUE))
            s = qd(settle)
            y = ql.BondFunctions.bondYield(b, ql.BondPrice(clean, ql.BondPrice.Clean), dc, ql.Compounded,
                                           FREQ[CA_FREQ], s, 1e-14, 1000, 0.05)
            a = ql.BondFunctions.accruedAmount(b, s)
            out.writerow(["callable", settle, label, end, redemption, repr(y), repr(clean), repr(a), "true"])


if __name__ == "__main__":
    main()
