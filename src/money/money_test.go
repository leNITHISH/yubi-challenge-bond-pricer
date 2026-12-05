package money

import (
	"math"
	"testing"
)

// RBI, "Government Securities Market: A Primer" (2020), Q22:
// 8.83% 2023 G-Sec, face Rs 5 crore, clean 100.50, last coupon 25 Nov 2013,
// settlement 30 Jan 2014, 65 days on 30/360.
// Published: accrued 1.5943, dirty 102.0943, consideration Rs 5,10,47,150.
func TestRBIConsiderationExample(t *testing.T) {
	accrued, err := RoundPer100(8.83 * 65 / 360) // 1.594305... before rounding
	if err != nil {
		t.Fatal(err)
	}
	if accrued != 15943 {
		t.Fatalf("accrued = %d, want 15943 (1.5943)", accrued)
	}
	clean, err := RoundPer100(100.50)
	if err != nil {
		t.Fatal(err)
	}
	dirty := clean + accrued
	if dirty != 1020943 {
		t.Fatalf("dirty = %d, want 1020943 (102.0943)", dirty)
	}
	got, err := Consideration(5_00_00_000, dirty)
	if err != nil {
		t.Fatal(err)
	}
	if want := Paise(5_10_47_150_00); got != want {
		t.Fatalf("consideration = %d paise, want %d", got, want)
	}
}

func TestRoundPer100(t *testing.T) {
	tests := []struct {
		in   float64
		want Per100E4
	}{
		{1.59434, 15943},
		{1.59436, 15944},
		{-1.59436, -15944},
		{0, 0},
		{100.5, 1005000},
	}
	for _, tc := range tests {
		got, err := RoundPer100(tc.in)
		if err != nil {
			t.Errorf("RoundPer100(%v): unexpected error %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("RoundPer100(%v) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestRoundPer100Rejects(t *testing.T) {
	for _, in := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 1e13} {
		if got, err := RoundPer100(in); err == nil {
			t.Errorf("RoundPer100(%v) = %d, want an error", in, got)
		}
	}
}

// Hand calculation: Rs 1 face at 0.5000 per 100 is 0.5 paise exactly.
// Half-up gives 1 paisa. This test pins the tie rule.
func TestConsiderationTieRoundsUp(t *testing.T) {
	got, err := Consideration(1, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if got != 1 {
		t.Fatalf("got %d paise, want 1", got)
	}
}

func TestConsiderationRejects(t *testing.T) {
	tests := []struct {
		name  string
		face  int64
		dirty Per100E4
	}{
		{"zero face", 0, 1020943},
		{"negative face", -100, 1020943},
		{"zero price", 100, 0},
		{"negative price", 100, -1},
		{"overflow", math.MaxInt64 / 1000, 1020943},
	}
	for _, tc := range tests {
		if got, err := Consideration(tc.face, tc.dirty); err == nil {
			t.Errorf("%s: got %d, want an error", tc.name, got)
		}
	}
}

func TestPer100E4String(t *testing.T) {
	for v, want := range map[Per100E4]string{1020943: "102.0943", 15943: "1.5943", -2201: "-0.2201", 5: "0.0005", 0: "0.0000"} {
		if got := v.String(); got != want {
			t.Errorf("%d: got %q, want %q", v, got, want)
		}
	}
}
