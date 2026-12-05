"""Generate coupon-schedule reference vectors with QuantLib.

Usage (from the repo root):
    tools/.venv/bin/python -I tools/gen_schedule_vectors.py > tests/vectors/schedule.csv

Each case is generated with no holidays (NullCalendar, Unadjusted), so it
checks only the cycle dates and ACT/ACT ICMA fractions, stubs included.
Backward generation from maturity when no first coupon date is given;
forward from the first coupon date otherwise (our convention, see
src/schedule).
"""

import csv
import sys

import QuantLib as ql

# id, issue, maturity, freq, eom, first_coupon
CASES = [
    ("regular-semi", "2024-06-15", "2027-06-15", 2, False, ""),
    ("short-first-stub", "2024-03-10", "2027-06-15", 2, False, ""),
    ("eom-true", "2024-03-15", "2027-06-30", 2, True, ""),
    ("eom-false", "2024-03-15", "2027-06-30", 2, False, ""),
    ("feb29-annual", "2023-05-01", "2028-02-29", 1, True, ""),
    ("quarterly-stub", "2024-01-20", "2026-11-05", 4, False, ""),
    ("monthly-eom", "2025-01-10", "2025-12-31", 12, True, ""),
    ("long-first-stub", "2024-01-10", "2027-06-15", 2, False, "2024-12-15"),
    ("odd-last-sebi2016", "2016-07-01", "2018-06-30", 2, False, "2017-01-01"),
    ("sebi-annual", "2020-12-14", "2025-12-14", 1, False, ""),
]


def qd(s):
    y, m, d = map(int, s.split("-"))
    return ql.Date(d, m, y)


def iso(d):
    return f"{d.year():04d}-{d.month():02d}-{d.dayOfMonth():02d}"


def main():
    out = csv.writer(sys.stdout, lineterminator="\n")
    out.writerow(["case", "issue", "maturity", "freq", "eom", "first_coupon",
                  "period", "start", "end", "icma_year_fraction"])
    for cid, issue, mat, freq, eom, first in CASES:
        tenor = ql.Period(12 // freq, ql.Months)
        if first:
            sched = ql.Schedule(qd(issue), qd(mat), tenor, ql.NullCalendar(), ql.Unadjusted,
                                ql.Unadjusted, ql.DateGeneration.Forward, eom, qd(first))
        else:
            sched = ql.Schedule(qd(issue), qd(mat), tenor, ql.NullCalendar(), ql.Unadjusted,
                                ql.Unadjusted, ql.DateGeneration.Backward, eom)
        dc = ql.ActualActual(ql.ActualActual.ISMA, sched)
        dates = list(sched)
        for i in range(len(dates) - 1):
            a, b = dates[i], dates[i + 1]
            out.writerow([cid, issue, mat, freq, "true" if eom else "false", first,
                          i, iso(a), iso(b), repr(dc.yearFraction(a, b))])


if __name__ == "__main__":
    main()
