"""Generate the SYNTHETIC (price, quantity) demand sample used by the
elasticity feature (D14). Standard library only, fixed seed: re-running
gives the same file.

Usage (from the repo root):
    python3 -I tools/gen_demand.py > data/demand/synthetic-demand.csv

Model: quantity = 5000 x (price/100)^E x noise, with true elasticity
E = -1.8 and lognormal noise (sigma 0.02), prices 90..110 per 100 face.
The price range is wide relative to the noise so the fitted slope has a
standard error of about 0.05 (a first version with 96..104 and 5% noise
had about 0.34 and fitted -2.49).
Quantity is notional demanded in Rs crore. This is not market data.
"""

import csv
import math
import random
import sys

SEED = 20261205
TRUE_ELASTICITY = -1.8


def main():
    rng = random.Random(SEED)
    out = csv.writer(sys.stdout, lineterminator="\n")
    out.writerow(["price", "quantity"])
    for i in range(41):
        price = 90 + i * 0.5
        q = 5000 * (price / 100) ** TRUE_ELASTICITY * math.exp(rng.gauss(0, 0.02))
        out.writerow([f"{price:.2f}", f"{q:.2f}"])


if __name__ == "__main__":
    main()
