package bond

import (
	"strings"
	"testing"

	"github.com/leNITHISH/yubi-challenge-bond-pricer/src/daycount"
)

const valid = `{
  "id": "T1", "type": "fixed", "face_value": 1000000, "coupon_pct": 8.95,
  "coupon_frequency": 1, "issue_date": "2020-12-14", "maturity_date": "2025-12-14",
  "day_count": "ACT/ACT SEBI", "calendar": "in-mumbai",
  "coupon_holiday_rule": "following", "maturity_holiday_rule": "preceding",
  "maturity_holiday_interest": "full", "coupon_rounding": "rupee", "record_days": 15
}`

func TestParseValid(t *testing.T) {
	b, err := Parse(strings.NewReader(valid))
	if err != nil {
		t.Fatal(err)
	}
	if b.Kind != Fixed || b.Face != 1000000 || b.Freq != 1 || b.DayCount != daycount.ActActSEBI || b.RecordDays != 15 {
		t.Errorf("parsed %+v", b)
	}
}

func TestSampleTermSheetsLoad(t *testing.T) {
	for _, p := range []string{"../../data/bonds/sebi-ncs-example.json", "../../data/bonds/sebi-2016-semiannual.json"} {
		if _, err := Load(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestParseRejects(t *testing.T) {
	tests := []struct {
		name      string
		old, new  string // replacement applied to valid
		wantInErr string
	}{
		{"unknown field", `"id": "T1"`, `"id": "T1", "coupon": 8.95`, "unknown field"},
		{"missing coupon", `"coupon_pct": 8.95,`, ``, "missing coupon_pct"},
		{"missing day count", `"day_count": "ACT/ACT SEBI",`, ``, "missing day_count"},
		{"bad day count", `"ACT/ACT SEBI"`, `"30/360"`, "unknown convention"},
		{"negative face", `1000000`, `-5`, "face_value must be positive"},
		{"zero coupon rate", `8.95`, `0`, "coupon_pct must be"},
		{"bad frequency", `"coupon_frequency": 1`, `"coupon_frequency": 3`, "coupon_frequency must be"},
		{"maturity before issue", `"2025-12-14"`, `"2019-12-14"`, "must be after issue_date"},
		{"bad date", `"2020-12-14"`, `"2020-02-30"`, "issue_date"},
		{"bad type", `"fixed"`, `"floating"`, "type \"floating\" unknown"},
		{"bad rule", `"following"`, `"modified following"`, "coupon_holiday_rule"},
		{"bad rounding", `"rupee"`, `"crore"`, "coupon_rounding"},
		{"record days", `"record_days": 15`, `"record_days": -1`, "record_days"},
		{"month end without eom", `"2025-12-14"`, `"2025-12-31"`, "state eom"},
		{"first coupon before issue", `"day_count"`, `"first_coupon_date": "2019-01-01", "day_count"`, "first_coupon_date"},
		{"to_payment_date with following", "\"preceding\",\n  \"maturity_holiday_interest\": \"full\"",
			"\"following\",\n  \"maturity_holiday_interest\": \"to_payment_date\"", "needs maturity_holiday_rule preceding"},
		{"two documents", `}`, `} {}`, "more than one JSON value"},
	}
	for _, tc := range tests {
		in := strings.Replace(valid, tc.old, tc.new, 1)
		if in == valid {
			t.Fatalf("%s: replacement did not apply", tc.name)
		}
		_, err := Parse(strings.NewReader(in))
		if err == nil {
			t.Errorf("%s: accepted", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.wantInErr) {
			t.Errorf("%s: error %q does not mention %q", tc.name, err, tc.wantInErr)
		}
	}
}

func TestZeroCouponRejectsCouponFields(t *testing.T) {
	zero := `{"id":"Z","type":"zero","face_value":100,"issue_date":"2024-01-01","maturity_date":"2025-01-01",
	          "day_count":"ACT/365F","calendar":"in-mumbai","maturity_holiday_rule":"preceding","record_days":0,"yield_frequency":1}`
	if _, err := Parse(strings.NewReader(zero)); err != nil {
		t.Fatalf("valid zero rejected: %v", err)
	}
	withCoupon := strings.Replace(zero, `"face_value":100`, `"face_value":100,"coupon_pct":5`, 1)
	if _, err := Parse(strings.NewReader(withCoupon)); err == nil || !strings.Contains(err.Error(), "coupon_pct not allowed") {
		t.Errorf("zero with coupon_pct: got %v", err)
	}
}

// All problems are reported at once, not just the first.
func TestReportsEveryError(t *testing.T) {
	_, err := Parse(strings.NewReader(`{"id":"X","type":"fixed"}`))
	if err == nil {
		t.Fatal("accepted")
	}
	for _, want := range []string{"missing face_value", "missing issue_date", "missing coupon_pct", "missing record_days"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q", want)
		}
	}
}

func TestRedemptionsAndCalls(t *testing.T) {
	ok := strings.Replace(valid, `"record_days": 15`, `"record_days": 15,
	  "redemptions": [{"date":"2024-12-14","pct":40},{"date":"2025-12-14","pct":60}],
	  "call_schedule": [{"date":"2023-12-14","price":101}]`, 1)
	b, err := Parse(strings.NewReader(ok))
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Redemptions) != 2 || b.Redemptions[1].Pct != 60 || len(b.Calls) != 1 || b.Calls[0].Price != 101 {
		t.Errorf("parsed %+v %+v", b.Redemptions, b.Calls)
	}
	bad := map[string][2]string{
		"sum not 100":       {`"pct":60}`, `"pct":59}`},
		"last not maturity": {`{"date":"2025-12-14","pct":60}`, `{"date":"2025-06-14","pct":60}`},
		"unsorted":          {`"redemptions": [{"date":"2024-12-14"`, `"redemptions": [{"date":"2026-12-14"`},
		"missing pct":       {`"pct":40}`, `"pcnt":40}`},
		"call at maturity":  {`"date":"2023-12-14","price":101`, `"date":"2025-12-14","price":101`},
		"call price zero":   {`"price":101`, `"price":0`},
		"empty calls":       {`[{"date":"2023-12-14","price":101}]`, `[]`},
	}
	for name, r := range bad {
		in := strings.Replace(ok, r[0], r[1], 1)
		if in == ok {
			t.Fatalf("%s: replacement did not apply", name)
		}
		if _, err := Parse(strings.NewReader(in)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
