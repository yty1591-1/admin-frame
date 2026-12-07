package domain

import (
	"fmt"
	"testing"
	"time"
)

func TestCheckDigitsMatchesProvisioningVectors(t *testing.T) {
	cases := []struct {
		body string
		want string
		sn   string
	}{
		{"XSR31264700001", "68", "XSR3126470000168"},
		{"XSR31264799999", "83", "XSR3126479999983"},
		{"XSR32264700001", "07", "XSR3226470000107"},
		{"XSDEV260100001", "24", "XSDEV26010000124"},
	}
	for _, tc := range cases {
		got, err := CheckDigits(tc.body)
		if err != nil || got != tc.want {
			t.Fatalf("CheckDigits(%s)=%q err=%v want %s", tc.body, got, err, tc.want)
		}
		composed, err := ComposeSN(tc.body)
		if err != nil || composed != tc.sn {
			t.Fatalf("ComposeSN(%s)=%q err=%v", tc.body, composed, err)
		}
	}
}

func TestParseSNAcceptsAndRejectsDocumentedExamples(t *testing.T) {
	for _, sn := range []string{"XSR3126470000168", "XSR3126479999983", "XSR3226470000107"} {
		got, err := ParseSN(sn, false)
		if err != nil || got != sn {
			t.Fatalf("ParseSN(%s)=%q err=%v", sn, got, err)
		}
	}
	if _, err := ParseSN("XSDEV26010000124", false); err == nil {
		t.Fatal("DEV should be rejected without allowDev")
	}
	if got, err := ParseSN("XSDEV26010000124", true); err != nil || got != "XSDEV26010000124" {
		t.Fatalf("DEV allowDev parse=%q err=%v", got, err)
	}
	if _, err := ParseSN("XSR3126470000169", false); err == nil {
		t.Fatal("bad check digit should fail")
	}
	if _, err := ParseSN("XSR3126540000148", false); err == nil {
		t.Fatal("WW=54 should fail")
	}
	if _, err := ParseSN("ZZR3126470000107", false); err == nil {
		t.Fatal("unknown brand should fail")
	}
	normalized, err := ParseSN("XS-R31-2647-00001-68", false)
	if err != nil || normalized != "XSR3126470000168" {
		t.Fatalf("normalized display form=%q err=%v", normalized, err)
	}
	normalized, err = ParseSN("XSR312647OOOO168", false)
	if err != nil || normalized != "XSR3126470000168" {
		t.Fatalf("O→0 normalize=%q err=%v", normalized, err)
	}
}

func TestModelCodeFromRobotID(t *testing.T) {
	sn, err := BuildSN("Q31", "2647", 168)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := ModelCodeFromRobotID(sn)
	if !ok || got != "Q31" {
		t.Fatalf("ModelCodeFromRobotID(%s)=%q ok=%v", sn, got, ok)
	}
	if _, ok := ModelCodeFromRobotID("short"); ok {
		t.Fatal("expected short id to fail")
	}
}

func TestParseModelCodeAndBuildSN(t *testing.T) {
	for _, code := range []string{"R31", "Q51", "A21", "H11", "M73"} {
		if _, err := ParseModelCode(code); err != nil {
			t.Fatalf("ParseModelCode(%s)=%v", code, err)
		}
	}
	for _, bad := range []string{"", "R3", "R311", "X31", "R01", "R81", "R30", "DEV", "r31"} {
		if bad == "r31" {
			got, err := ParseModelCode(bad)
			if err != nil || got != "R31" {
				t.Fatalf("lowercase model should normalize: got=%q err=%v", got, err)
			}
			continue
		}
		if _, err := ParseModelCode(bad); err == nil {
			t.Fatalf("ParseModelCode(%q) should fail", bad)
		}
	}
	sn, err := BuildSN("R31", "2647", 1)
	if err != nil || sn != "XSR3126470000168" {
		t.Fatalf("BuildSN=%q err=%v", sn, err)
	}
}

func TestISOYearWeek(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	year, week := now.ISOWeek()
	want := fmt.Sprintf("%02d%02d", year%100, week)
	if got := ISOYearWeek(now); got != want {
		t.Fatalf("ISOYearWeek=%s want %s", got, want)
	}
}
