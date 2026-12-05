// Package bond reads and validates a term sheet (decision D4). Every field
// that changes a cash flow must be stated; nothing silently defaults.
package bond

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/date"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
)

// Kind is the bond structure.
type Kind uint8

const (
	_     Kind = iota
	Fixed      // fixed-rate coupon bond, bullet redemption
	Zero       // zero-coupon bond
)

// MaturityInterest says how much interest the final coupon pays when the
// maturity date is a holiday and redemption moves to an earlier day (O2).
type MaturityInterest uint8

const (
	_             MaturityInterest = iota
	FullPeriod                     // full final coupon (SEBI master circular example)
	ToPaymentDate                  // interest only up to the actual payment date
)

// Rounding is how each coupon payment is rounded (D20).
type Rounding uint8

const (
	_          Rounding = iota
	RoundRupee          // nearest rupee (SEBI 2013 note, FIMMDA)
	RoundPaise          // nearest paisa
	RoundNone           // exact, e.g. per-100 analytics
)

// Redemption repays Pct percent of the original face value on Date (P4).
type Redemption struct {
	Date date.Date
	Pct  float64
}

// Call lets the issuer redeem all outstanding principal on Date at Price
// per 100 of outstanding face (P4). Exercise notice is not modelled.
type Call struct {
	Date  date.Date
	Price float64
}

// Bond is a validated term sheet. Amounts are per bond of face value Face.
type Bond struct {
	ID               string
	Description      string
	Kind             Kind
	Face             int64 // rupees
	CouponPct        float64
	Freq             int // coupons per year
	Issue, Maturity  date.Date
	FirstCoupon      date.Date // valid only if HasFirstCoupon
	HasFirstCoupon   bool
	EOM              bool // coupon dates stick to month ends
	DayCount         daycount.Convention
	Calendar         string
	CouponRule       calendar.Rule
	MaturityRule     calendar.Rule
	MaturityInterest MaturityInterest
	CouponRounding   Rounding
	RecordDays       int          // record date = due date minus this many calendar days
	YieldFreq        int          // zero-coupon only: compounding periods per year for the quoted yield
	Redemptions      []Redemption // empty: whole face repaid at maturity (bullet)
	Calls            []Call
}

// raw mirrors the JSON. Pointers distinguish "missing" from zero.
type raw struct {
	ID               *string  `json:"id"`
	Description      string   `json:"description"`
	Type             *string  `json:"type"`
	FaceValue        *int64   `json:"face_value"`
	CouponPct        *float64 `json:"coupon_pct"`
	CouponFrequency  *int     `json:"coupon_frequency"`
	IssueDate        *string  `json:"issue_date"`
	MaturityDate     *string  `json:"maturity_date"`
	FirstCouponDate  *string  `json:"first_coupon_date"`
	EOM              *bool    `json:"eom"`
	DayCount         *string  `json:"day_count"`
	Calendar         *string  `json:"calendar"`
	CouponRule       *string  `json:"coupon_holiday_rule"`
	MaturityRule     *string  `json:"maturity_holiday_rule"`
	MaturityInterest *string  `json:"maturity_holiday_interest"`
	CouponRounding   *string  `json:"coupon_rounding"`
	RecordDays       *int     `json:"record_days"`
	YieldFrequency   *int     `json:"yield_frequency"`
	Redemptions      []struct {
		Date *string  `json:"date"`
		Pct  *float64 `json:"pct"`
	} `json:"redemptions"`
	CallSchedule []struct {
		Date  *string  `json:"date"`
		Price *float64 `json:"price"`
	} `json:"call_schedule"`
}

// Load reads a term sheet from a JSON file.
func Load(path string) (Bond, error) {
	f, err := os.Open(path)
	if err != nil {
		return Bond{}, fmt.Errorf("bond: %w", err)
	}
	defer f.Close()
	b, err := Parse(f)
	if err != nil {
		return Bond{}, fmt.Errorf("%s: %w", path, err)
	}
	return b, nil
}

// Parse reads and validates one term sheet.
func Parse(r io.Reader) (Bond, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return Bond{}, fmt.Errorf("bond: %w", err)
	}
	var in raw
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return Bond{}, fmt.Errorf("bond: %w", err)
	}
	if dec.More() {
		return Bond{}, errors.New("bond: more than one JSON value in term sheet")
	}
	return in.validate()
}

type errs struct{ list []error }

func (e *errs) add(format string, a ...any) { e.list = append(e.list, fmt.Errorf(format, a...)) }

func (e *errs) err() error {
	if len(e.list) == 0 {
		return nil
	}
	return fmt.Errorf("bond: invalid term sheet: %w", errors.Join(e.list...))
}

func (in raw) validate() (Bond, error) {
	var e errs
	var b Bond
	req := func(present bool, name string) bool {
		if !present {
			e.add("missing %s", name)
		}
		return present
	}
	forbid := func(present bool, name, why string) {
		if present {
			e.add("%s not allowed: %s", name, why)
		}
	}

	if req(in.ID != nil, "id") {
		if b.ID = *in.ID; b.ID == "" {
			e.add("id is empty")
		}
	}
	b.Description = in.Description
	if req(in.Type != nil, "type") {
		switch *in.Type {
		case "fixed":
			b.Kind = Fixed
		case "zero":
			b.Kind = Zero
		default:
			e.add("type %q unknown (want fixed or zero)", *in.Type)
		}
	}
	if req(in.FaceValue != nil, "face_value") {
		if b.Face = *in.FaceValue; b.Face <= 0 {
			e.add("face_value must be positive, got %d", b.Face)
		}
	}
	parseDate := func(p *string, name string) (date.Date, bool) {
		if !req(p != nil, name) {
			return 0, false
		}
		d, err := date.Parse(*p)
		if err != nil {
			e.add("%s: %v", name, err)
			return 0, false
		}
		return d, true
	}
	issueOK, matOK := false, false
	b.Issue, issueOK = parseDate(in.IssueDate, "issue_date")
	b.Maturity, matOK = parseDate(in.MaturityDate, "maturity_date")
	if issueOK && matOK && b.Maturity <= b.Issue {
		e.add("maturity_date %v must be after issue_date %v", b.Maturity, b.Issue)
	}
	if req(in.DayCount != nil, "day_count") {
		c, err := daycount.Parse(*in.DayCount)
		if err != nil {
			e.add("%v", err)
		}
		b.DayCount = c
	}
	if req(in.Calendar != nil, "calendar") {
		if b.Calendar = *in.Calendar; b.Calendar == "" {
			e.add("calendar is empty")
		}
	}
	if req(in.MaturityRule != nil, "maturity_holiday_rule") {
		b.MaturityRule = parseRule(*in.MaturityRule, "maturity_holiday_rule", &e)
	}
	if req(in.RecordDays != nil, "record_days") {
		if b.RecordDays = *in.RecordDays; b.RecordDays < 0 || b.RecordDays > 60 {
			e.add("record_days must be 0..60, got %d", b.RecordDays)
		}
	}

	switch b.Kind {
	case Fixed:
		if req(in.CouponPct != nil, "coupon_pct") {
			b.CouponPct = *in.CouponPct
			if math.IsNaN(b.CouponPct) || b.CouponPct <= 0 || b.CouponPct >= 100 {
				e.add("coupon_pct must be in (0, 100), got %v", b.CouponPct)
			}
		}
		if req(in.CouponFrequency != nil, "coupon_frequency") {
			switch b.Freq = *in.CouponFrequency; b.Freq {
			case 1, 2, 4, 12:
			default:
				e.add("coupon_frequency must be 1, 2, 4 or 12, got %d", b.Freq)
			}
		}
		if in.FirstCouponDate != nil {
			if d, ok := parseDate(in.FirstCouponDate, "first_coupon_date"); ok {
				b.FirstCoupon, b.HasFirstCoupon = d, true
				if issueOK && matOK && (d <= b.Issue || d > b.Maturity) {
					e.add("first_coupon_date %v must be after issue_date and not after maturity_date", d)
				}
			}
		}
		// The roll date anchors the coupon cycle. If it is a month end, the
		// term sheet must say whether coupons follow month ends.
		anchor := b.Maturity
		if b.HasFirstCoupon {
			anchor = b.FirstCoupon
		}
		if in.EOM != nil {
			b.EOM = *in.EOM
		} else if (matOK || b.HasFirstCoupon) && anchor.IsEndOfMonth() {
			e.add("coupon cycle is anchored on month end %v: state eom true or false", anchor)
		}
		if req(in.CouponRule != nil, "coupon_holiday_rule") {
			b.CouponRule = parseRule(*in.CouponRule, "coupon_holiday_rule", &e)
		}
		if req(in.MaturityInterest != nil, "maturity_holiday_interest") {
			switch *in.MaturityInterest {
			case "full":
				b.MaturityInterest = FullPeriod
			case "to_payment_date":
				b.MaturityInterest = ToPaymentDate
				if b.MaturityRule == calendar.Following {
					e.add("maturity_holiday_interest to_payment_date needs maturity_holiday_rule preceding")
				}
			default:
				e.add("maturity_holiday_interest %q unknown (want full or to_payment_date)", *in.MaturityInterest)
			}
		}
		forbid(in.YieldFrequency != nil, "yield_frequency", "a coupon bond's yield compounds at its coupon frequency")
		if req(in.CouponRounding != nil, "coupon_rounding") {
			switch *in.CouponRounding {
			case "rupee":
				b.CouponRounding = RoundRupee
			case "paise":
				b.CouponRounding = RoundPaise
			case "none":
				b.CouponRounding = RoundNone
			default:
				e.add("coupon_rounding %q unknown (want rupee, paise or none)", *in.CouponRounding)
			}
		}
		b.Redemptions = in.redemptions(&e, b, issueOK && matOK)
		b.Calls = in.calls(&e, b, issueOK && matOK)
	case Zero:
		why := "zero-coupon bond has no coupons"
		forbid(in.CouponPct != nil, "coupon_pct", why)
		forbid(in.CouponFrequency != nil, "coupon_frequency", why)
		forbid(in.FirstCouponDate != nil, "first_coupon_date", why)
		forbid(in.EOM != nil, "eom", why)
		forbid(in.CouponRule != nil, "coupon_holiday_rule", why)
		forbid(in.MaturityInterest != nil, "maturity_holiday_interest", why)
		forbid(in.CouponRounding != nil, "coupon_rounding", why)
		forbid(in.Redemptions != nil, "redemptions", "zero-coupon bond repays at maturity")
		forbid(in.CallSchedule != nil, "call_schedule", "calls on zero-coupon bonds are not supported")
		if req(in.YieldFrequency != nil, "yield_frequency") {
			switch b.YieldFreq = *in.YieldFrequency; b.YieldFreq {
			case 1, 2, 4, 12:
			default:
				e.add("yield_frequency must be 1, 2, 4 or 12, got %d", b.YieldFreq)
			}
		}
	}
	if err := e.err(); err != nil {
		return Bond{}, err
	}
	return b, nil
}

func parseRule(s, name string, e *errs) calendar.Rule {
	switch s {
	case "following":
		return calendar.Following
	case "preceding":
		return calendar.Preceding
	}
	e.add("%s %q unknown (want following or preceding)", name, s)
	return 0
}

// redemptions validates the amortisation schedule: dates strictly increasing
// within (issue, maturity], the last on maturity, percentages positive and
// adding up to 100 (invariant 6). Whether each date is a coupon date is
// checked when the schedule is built.
func (in raw) redemptions(e *errs, b Bond, datesOK bool) []Redemption {
	if in.Redemptions == nil {
		return nil
	}
	if len(in.Redemptions) == 0 {
		e.add("redemptions is empty: omit it for a bullet bond")
		return nil
	}
	var out []Redemption
	var sum float64
	for i, r := range in.Redemptions {
		if r.Date == nil || r.Pct == nil {
			e.add("redemptions[%d] needs date and pct", i)
			continue
		}
		d, err := date.Parse(*r.Date)
		if err != nil {
			e.add("redemptions[%d]: %v", i, err)
			continue
		}
		if math.IsNaN(*r.Pct) || *r.Pct <= 0 || *r.Pct > 100 {
			e.add("redemptions[%d]: pct must be in (0, 100], got %v", i, *r.Pct)
		}
		if len(out) > 0 && d <= out[len(out)-1].Date {
			e.add("redemptions[%d]: %v is not after the previous date", i, d)
		}
		if datesOK && (d <= b.Issue || d > b.Maturity) {
			e.add("redemptions[%d]: %v is outside issue..maturity", i, d)
		}
		sum += *r.Pct
		out = append(out, Redemption{Date: d, Pct: *r.Pct})
	}
	if math.Abs(sum-100) > 1e-9 {
		e.add("redemptions add up to %v%%, must be 100%%", sum)
	}
	if datesOK && len(out) > 0 && out[len(out)-1].Date != b.Maturity {
		e.add("last redemption %v must be on maturity_date %v", out[len(out)-1].Date, b.Maturity)
	}
	return out
}

// calls validates the call schedule: dates strictly increasing and strictly
// between issue and maturity, prices positive.
func (in raw) calls(e *errs, b Bond, datesOK bool) []Call {
	if in.CallSchedule == nil {
		return nil
	}
	var out []Call
	for i, c := range in.CallSchedule {
		if c.Date == nil || c.Price == nil {
			e.add("call_schedule[%d] needs date and price", i)
			continue
		}
		d, err := date.Parse(*c.Date)
		if err != nil {
			e.add("call_schedule[%d]: %v", i, err)
			continue
		}
		if math.IsNaN(*c.Price) || *c.Price <= 0 || *c.Price > 1000 {
			e.add("call_schedule[%d]: price must be in (0, 1000], got %v", i, *c.Price)
		}
		if len(out) > 0 && d <= out[len(out)-1].Date {
			e.add("call_schedule[%d]: %v is not after the previous date", i, d)
		}
		if datesOK && (d <= b.Issue || d >= b.Maturity) {
			e.add("call_schedule[%d]: %v must be strictly between issue and maturity", i, d)
		}
		out = append(out, Call{Date: d, Price: *c.Price})
	}
	if len(out) == 0 && len(in.CallSchedule) == 0 {
		e.add("call_schedule is empty: omit it for a non-callable bond")
	}
	return out
}
