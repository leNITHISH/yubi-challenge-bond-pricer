package cashflow

import (
	"testing"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/bond"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/calendar"
	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/schedule"
)

func build(t *testing.T, path string, edit func(*bond.Bond)) []Flow {
	t.Helper()
	cal, err := calendar.Load("../../data/calendars/in-mumbai.json")
	if err != nil {
		t.Fatal(err)
	}
	b, err := bond.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(&b)
	}
	s, err := schedule.Build(b, cal)
	if err != nil {
		t.Fatal(err)
	}
	flows, err := Build(b, s)
	if err != nil {
		t.Fatal(err)
	}
	return flows
}

type want struct {
	kind              Kind
	due, pay, record  string
	amount            float64
	accrualEnd        string // "" to skip
	coveredByHolidays bool
}

func check(t *testing.T, got []Flow, ws []want) {
	t.Helper()
	if len(got) != len(ws) {
		t.Fatalf("%d flows, want %d", len(got), len(ws))
	}
	for i, w := range ws {
		g := got[i]
		if g.Kind != w.kind || g.Due.String() != w.due || g.Pay.String() != w.pay || g.Amount != w.amount ||
			g.Covered != w.coveredByHolidays {
			t.Errorf("flow %d: got %v due %v pay %v amount %v covered %v; want %v due %s pay %s amount %v covered %v",
				i, g.Kind, g.Due, g.Pay, g.Amount, g.Covered, w.kind, w.due, w.pay, w.amount, w.coveredByHolidays)
		}
		if w.record != "" && g.Record.String() != w.record {
			t.Errorf("flow %d: record date %v, want %s", i, g.Record, w.record)
		}
		if w.accrualEnd != "" && g.AccrualEnd.String() != w.accrualEnd {
			t.Errorf("flow %d: accrual ends %v, want %s", i, g.AccrualEnd, w.accrualEnd)
		}
	}
}

// SEBI NCS master circular (15 Oct 2025), Chapter III, Table 1, every row:
// coupons of Rs 89,500 due 14 Dec, the 2024 one paid Mon 16 Dec, the 2025 one
// and the principal paid Fri 12 Dec; total Rs 14,47,500.
// Record dates: NCS Regulations 23(7)(b), "fifteen days prior to the due date".
func TestSEBIMasterCircularCashFlows(t *testing.T) {
	flows := build(t, "../../data/bonds/sebi-ncs-example.json", nil)
	check(t, flows, []want{
		{Coupon, "2021-12-14", "2021-12-14", "2021-11-29", 89500, "", true},
		{Coupon, "2022-12-14", "2022-12-14", "2022-11-29", 89500, "", true},
		{Coupon, "2023-12-14", "2023-12-14", "2023-11-29", 89500, "", true},
		{Coupon, "2024-12-14", "2024-12-16", "2024-11-29", 89500, "2024-12-14", true},
		{Coupon, "2025-12-14", "2025-12-12", "2025-11-29", 89500, "2025-12-14", true},
		{Principal, "2025-12-14", "2025-12-12", "2025-11-29", 1000000, "", true},
	})
	var total float64
	for _, f := range flows {
		total += f.Amount
	}
	if total != 1447500 {
		t.Errorf("total %v, want 1447500", total)
	}
}

// O2 alternative: interest only up to the actual payment date. Hand calculation:
// 14 Dec 2024 -> 12 Dec 2025 = 363 days; 89,500 x 363/365 = 89,009.59 -> Rs 89,010.
func TestMaturityInterestToPaymentDate(t *testing.T) {
	flows := build(t, "../../data/bonds/sebi-ncs-example.json", func(b *bond.Bond) {
		b.MaturityInterest = bond.ToPaymentDate
	})
	last := flows[len(flows)-2]
	if last.Amount != 89010 || last.AccrualEnd.String() != "2025-12-12" {
		t.Errorf("final coupon %v accruing to %v, want 89010 to 2025-12-12", last.Amount, last.AccrualEnd)
	}
}

// SEBI CIR/IMD/DF-1/122/2016 para 3(a): issued 1 Jul 2016, maturity 30 Jun
// 2018, coupons 1 Jan / 1 Jul. 1 Jan 2017 is a Sunday: paid 2 Jan 2017,
// interest only up to 31 Dec 2016, later dates stay 1 Jul 2017 and 1 Jan 2018.
// The circular gives no rate or face; amounts are hand calculations at an
// assumed 8.95% on Rs 10,00,000 with the SEBI leap rule (para 3(b)):
//
//	1 Jul 16-1 Jan 17: 184 days, 2016 window has 29 Feb -> /366: 89,500x184/366 = 44,994.54 -> 44,995
//	1 Jan 17-1 Jul 17: 181/365 -> 44,382.19 -> 44,382
//	1 Jul 17-1 Jan 18: 184/365 -> 45,117.81 -> 45,118
//	1 Jan 18-30 Jun 18: 180/365 -> 44,136.99 -> 44,137 (short last period)
//
// 2016-2018 is outside the calendar's holiday list, so Covered is false.
func TestSEBI2016SemiAnnualExample(t *testing.T) {
	flows := build(t, "../../data/bonds/sebi-2016-semiannual.json", nil)
	check(t, flows, []want{
		{Coupon, "2017-01-01", "2017-01-02", "", 44995, "2017-01-01", false},
		{Coupon, "2017-07-01", "2017-07-01", "", 44382, "", false},
		{Coupon, "2018-01-01", "2018-01-01", "", 45118, "", false},
		{Coupon, "2018-06-30", "2018-06-30", "", 44137, "", false},
		{Principal, "2018-06-30", "2018-06-30", "", 1000000, "", false},
	})
}

// D20: the same first coupon rounded to paise: 44,994.5355 -> 44,994.54.
func TestPaiseRounding(t *testing.T) {
	flows := build(t, "../../data/bonds/sebi-2016-semiannual.json", func(b *bond.Bond) {
		b.CouponRounding = bond.RoundPaise
	})
	if flows[0].Amount != 44994.54 {
		t.Errorf("got %v, want 44994.54", flows[0].Amount)
	}
}

func TestZeroCoupon(t *testing.T) {
	flows := build(t, "../../data/bonds/sebi-ncs-example.json", func(b *bond.Bond) {
		b.Kind, b.CouponPct, b.Freq = bond.Zero, 0, 0
	})
	if len(flows) != 1 || flows[0].Kind != Principal || flows[0].Pay.String() != "2025-12-12" || flows[0].Amount != 1000000 {
		t.Errorf("zero-coupon flows: %+v", flows)
	}
}
