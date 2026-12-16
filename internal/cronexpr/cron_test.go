package cronexpr

import (
	"testing"
	"time"
)

func TestParseValidAndMacros(t *testing.T) {
	cases := []string{
		"0 14 * * 1-5",
		"*/15 0,12 1,15 JAN-DEC MON-FRI",
		"30 2 * * SUN,7",
		"0 0 * * MON-SUN",
		"@hourly",
		"@daily",
		"@weekly",
		"@monthly",
		"@yearly",
	}
	for _, tc := range cases {
		if _, err := Parse(tc); err != nil {
			t.Fatalf("Parse(%q) unexpected error: %v", tc, err)
		}
	}
}

func TestParseRejectsInvalid(t *testing.T) {
	bad := []string{
		"",
		"* * * *",
		"* * * * * *",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * 32 * *",
		"* * * 13 *",
		"* * * * 8",
		"*/0 * * * *",
		"10-5 * * * *",
	}
	for _, tc := range bad {
		if _, err := Parse(tc); err == nil {
			t.Fatalf("Parse(%q) expected error, got nil", tc)
		}
	}
}

func TestPOSIXDOMAndDOWUnion(t *testing.T) {
	// 15th OR Friday when neither DOM nor DOW is '*'
	e, err := Parse("0 9 15 * FRI")
	if err != nil {
		t.Fatal(err)
	}
	// 2026-12-15 is a Tuesday (15th) -> should match.
	if !e.MatchesDay(time.December, 15, time.Tuesday) {
		t.Fatal("expected 15th Tuesday to match DOM=15 OR DOW=FRI")
	}
	// 2026-12-18 is a Friday -> should match.
	if !e.MatchesDay(time.December, 18, time.Friday) {
		t.Fatal("expected 18th Friday to match DOM=15 OR DOW=FRI")
	}
	// 2026-12-16 is a Wednesday -> should not match.
	if e.MatchesDay(time.December, 16, time.Wednesday) {
		t.Fatal("expected 16th Wednesday not to match")
	}
}

func TestSimulateDSTSpringForwardAndFallBack(t *testing.T) {
	loc, err := time.LoadLocation("America/Chicago")
	if err != nil {
		t.Fatal(err)
	}

	// 02:30 local is skipped on US spring-forward (2027-03-14 in America/Chicago).
	skipExpr, err := Parse("30 2 * * *")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2027, 3, 13, 0, 0, 0, 0, time.UTC)
	end := time.Date(2027, 3, 16, 0, 0, 0, 0, time.UTC)
	simSkip := skipExpr.Simulate(start, end, loc)
	if len(simSkip.Hazards) != 1 || simSkip.Hazards[0].Kind != DSTSkipped {
		t.Fatalf("expected 1 spring_forward_skip hazard, got %+v", simSkip.Hazards)
	}
	if simSkip.Hazards[0].LocalWall != "2027-03-14 02:30" {
		t.Fatalf("unexpected local wall: %s", simSkip.Hazards[0].LocalWall)
	}
	// Out of 3 days (Mar 13, 14, 15), Mar 14 is skipped -> 2 occurrences.
	if len(simSkip.Occurrences) != 2 {
		t.Fatalf("expected 2 occurrences across 3 days with 1 DST skip, got %d", len(simSkip.Occurrences))
	}

	// 01:30 local repeats on US fall-back (2027-11-07 in America/Chicago).
	repExpr, err := Parse("30 1 * * *")
	if err != nil {
		t.Fatal(err)
	}
	fbStart := time.Date(2027, 11, 6, 0, 0, 0, 0, time.UTC)
	fbEnd := time.Date(2027, 11, 9, 0, 0, 0, 0, time.UTC)
	simRep := repExpr.Simulate(fbStart, fbEnd, loc)
	if len(simRep.Hazards) != 1 || simRep.Hazards[0].Kind != DSTRepeated {
		t.Fatalf("expected 1 fall_back_repeat hazard, got %+v", simRep.Hazards)
	}
	if simRep.Hazards[0].UTCFirst == "" || simRep.Hazards[0].UTCSecond == "" {
		t.Fatalf("expected both UTC instants populated, got %+v", simRep.Hazards[0])
	}
}
