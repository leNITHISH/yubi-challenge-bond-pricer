// Package money holds the fixed-point types used wherever a number is
// published or paid: prices per 100 of face value at four decimals, and
// cash amounts in paise. Discounting and yield solving stay in float64;
// values cross into this package exactly once, through an explicit rounding.
package money

import (
	"errors"
	"fmt"
	"math"
)

// Per100E4 is a price or accrued interest per Rs 100 of face value, in units
// of 0.0001. RBI and FIMMDA publish these quantities to four decimals, so
// 102.0943 is stored as 1020943.
type Per100E4 int64

// Paise is an amount of money in paise (1 rupee = 100 paise).
type Paise int64

const per100Scale = 10_000 // four decimal places

// maxExactFloat is 2^53: above this, float64 can no longer represent every
// integer, so a scaled value this large cannot be rounded reliably.
const maxExactFloat = 1 << 53

// RoundPer100 converts a float64 per-100 quantity to four decimals.
// Ties round half away from zero (math.Round).
func RoundPer100(x float64) (Per100E4, error) {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return 0, fmt.Errorf("money: cannot round %v to a per-100 amount", x)
	}
	scaled := math.Round(x * per100Scale)
	if math.Abs(scaled) >= maxExactFloat {
		return 0, fmt.Errorf("money: per-100 amount %v is out of range", x)
	}
	return Per100E4(scaled), nil
}

// Consideration is the cash paid for faceRupees of face value at a dirty
// price per 100: face × dirty / 100, in paise.
// In units: paise = faceRupees × 100 × (dirty/10_000) / 100 = faceRupees × dirty / 10_000.
// A fraction of a paisa left over rounds half up.
func Consideration(faceRupees int64, dirty Per100E4) (Paise, error) {
	if faceRupees <= 0 {
		return 0, fmt.Errorf("money: face value must be positive, got %d", faceRupees)
	}
	if dirty <= 0 {
		return 0, fmt.Errorf("money: dirty price must be positive, got %d (units of 0.0001 per 100)", dirty)
	}
	if faceRupees > math.MaxInt64/int64(dirty) {
		return 0, errors.New("money: face × price overflows int64")
	}
	num := faceRupees * int64(dirty)
	q, r := num/per100Scale, num%per100Scale
	if 2*r >= per100Scale {
		q++
	}
	return Paise(q), nil
}

// String formats the amount with exactly four decimals, e.g. "102.0943".
func (p Per100E4) String() string {
	sign, v := "", int64(p)
	if v < 0 {
		sign, v = "-", -v
	}
	return fmt.Sprintf("%s%d.%04d", sign, v/per100Scale, v%per100Scale)
}

// MarshalJSON writes the amount as a JSON number with four decimals.
func (p Per100E4) MarshalJSON() ([]byte, error) { return []byte(p.String()), nil }
