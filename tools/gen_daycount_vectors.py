"""Generate independent day-count reference vectors with QuantLib.

Usage (from the repo root):
    tools/.venv/bin/python -I tools/gen_daycount_vectors.py > tests/vectors/daycount.csv

The output is committed, so building and testing never need Python.
The random pairs use a fixed seed, so re-running gives the same file.
"""

import csv
import random
import sys

import QuantLib as ql

CONVENTIONS = {
    "30/360 US": ql.Thirty360(ql.Thirty360.USA),
    "30E/360": ql.Thirty360(ql.Thirty360.European),
    "ACT/360": ql.Actual360(),
    "ACT/365F": ql.Actual365Fixed(),
}
ICMA = ql.ActualActual(ql.ActualActual.ISMA)

# Hand-picked pairs that hit the special rules: 31st of the month, end of
# February in leap and non-leap years, year ends, same-day.
EDGE_PAIRS = [
    ((2023, 1, 31), (2023, 2, 28)), ((2023, 2, 28), (2023, 3, 31)),
    ((2024, 2, 28), (2024, 2, 29)), ((2024, 2, 29), (2024, 3, 31)),
    ((2023, 2, 28), (2024, 2, 29)), ((2024, 2, 29), (2025, 2, 28)),
    ((2023, 8, 31), (2023, 10, 31)), ((2023, 8, 30), (2023, 10, 31)),
    ((2023, 9, 18), (2023, 10, 31)), ((2023, 12, 31), (2024, 1, 31)),
    ((2013, 11, 25), (2014, 1, 30)), ((2024, 3, 31), (2024, 3, 31)),
    ((2020, 12, 14), (2025, 12, 14)), ((2023, 3, 31), (2023, 4, 30)),
    ((2023, 1, 30), (2023, 3, 31)), ((2023, 2, 28), (2023, 2, 28)),
]

FIELDS = ["convention", "start", "end", "ref_start", "ref_end", "freq", "days", "year_fraction"]


def qd(y, m, d):
    return ql.Date(d, m, y)


def iso(d):
    return f"{d.year():04d}-{d.month():02d}-{d.dayOfMonth():02d}"


def main():
    rng = random.Random(20261205)
    out = csv.writer(sys.stdout, lineterminator="\n")
    out.writerow(FIELDS)

    pairs = [(qd(*a), qd(*b)) for a, b in EDGE_PAIRS]
    lo, hi = qd(2000, 1, 1).serialNumber(), qd(2040, 12, 31).serialNumber()
    for _ in range(200):
        a = rng.randint(lo, hi)
        b = a + rng.randint(0, 3 * 366)
        pairs.append((ql.Date(a), ql.Date(min(b, hi))))

    for name, dc in CONVENTIONS.items():
        for a, b in pairs:
            out.writerow([name, iso(a), iso(b), "", "", "", dc.dayCount(a, b),
                          repr(dc.yearFraction(a, b))])

    # ACT/ACT ICMA needs the regular coupon period containing the accrual.
    for _ in range(200):
        freq = rng.choice([1, 2, 4, 12])
        ref_start = ql.Date(rng.randint(lo, hi))
        ref_end = ref_start + ql.Period(12 // freq, ql.Months)
        span = ref_end.serialNumber() - ref_start.serialNumber()
        a = ref_start + rng.randint(0, span)
        b = a + rng.randint(0, ref_end.serialNumber() - a.serialNumber())
        out.writerow(["ACT/ACT ICMA", iso(a), iso(b), iso(ref_start), iso(ref_end), freq,
                      ICMA.dayCount(a, b), repr(ICMA.yearFraction(a, b, ref_start, ref_end))])


if __name__ == "__main__":
    main()
