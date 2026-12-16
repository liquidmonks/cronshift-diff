// Package cronexpr parses 5-field POSIX/Vixie cron expressions and simulates
// firing timestamps across arbitrary timezones and Daylight Saving Time transitions.
package cronexpr

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
)

// Expr represents a parsed 5-field cron schedule.
type Expr struct {
	Raw          string
	Minutes      [60]bool
	Hours        [24]bool
	DOM          [32]bool // 1..31
	Months       [13]bool // 1..12
	DOW          [7]bool  // 0..6 (0 = Sunday)
	DOMWildcard  bool
	DOWWildcard  bool
	MinuteValues []int
	HourValues   []int
}

// DSTHazardKind classifies a Daylight Saving Time wall-clock anomaly.
type DSTHazardKind string

const (
	// DSTSkipped indicates a local wall-clock time that never occurs during a spring-forward gap.
	DSTSkipped DSTHazardKind = "spring_forward_skip"
	// DSTRepeated indicates a local wall-clock time that occurs twice during a fall-back overlap.
	DSTRepeated DSTHazardKind = "fall_back_repeat"
)

// DSTHazard records a specific calendar date and local wall-clock minute affected by a DST transition.
type DSTHazard struct {
	Kind      DSTHazardKind `json:"kind"`
	LocalWall string        `json:"local_wall"`
	TimeZone  string        `json:"timezone"`
	UTCFirst  string        `json:"utc_first,omitempty"`
	UTCSecond string        `json:"utc_second,omitempty"`
}

// Simulation holds all firing instants and DST anomalies across a simulation horizon.
type Simulation struct {
	Occurrences []time.Time
	Hazards     []DSTHazard
}

var monthNames = map[string]int{
	"JAN": 1, "FEB": 2, "MAR": 3, "APR": 4, "MAY": 5, "JUN": 6,
	"JUL": 7, "AUG": 8, "SEP": 9, "OCT": 10, "NOV": 11, "DEC": 12,
}

var dowNames = map[string]int{
	"SUN": 0, "MON": 1, "TUE": 2, "WED": 3, "THU": 4, "FRI": 5, "SAT": 6,
}

var macros = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

// Parse parses a 5-field cron expression or @macro.
func Parse(raw string) (*Expr, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("empty cron expression")
	}
	expanded := trimmed
	if m, ok := macros[strings.ToLower(trimmed)]; ok {
		expanded = m
	}
	fields := strings.Fields(expanded)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression %q must have 5 fields (got %d)", raw, len(fields))
	}

	e := &Expr{
		Raw:         trimmed,
		DOMWildcard: fields[2] == "*",
		DOWWildcard: fields[4] == "*",
	}

	mins, err := parseField(fields[0], 0, 59, nil, false)
	if err != nil {
		return nil, fmt.Errorf("minute field %q: %w", fields[0], err)
	}
	for _, v := range mins {
		e.Minutes[v] = true
	}
	e.MinuteValues = mins

	hrs, err := parseField(fields[1], 0, 23, nil, false)
	if err != nil {
		return nil, fmt.Errorf("hour field %q: %w", fields[1], err)
	}
	for _, v := range hrs {
		e.Hours[v] = true
	}
	e.HourValues = hrs

	doms, err := parseField(fields[2], 1, 31, nil, false)
	if err != nil {
		return nil, fmt.Errorf("day-of-month field %q: %w", fields[2], err)
	}
	for _, v := range doms {
		e.DOM[v] = true
	}

	mons, err := parseField(fields[3], 1, 12, monthNames, false)
	if err != nil {
		return nil, fmt.Errorf("month field %q: %w", fields[3], err)
	}
	for _, v := range mons {
		e.Months[v] = true
	}

	dows, err := parseField(fields[4], 0, 7, dowNames, true)
	if err != nil {
		return nil, fmt.Errorf("day-of-week field %q: %w", fields[4], err)
	}
	for _, v := range dows {
		e.DOW[v%7] = true
	}

	return e, nil
}

func parseField(field string, minVal, maxVal int, names map[string]int, isDOW bool) ([]int, error) {
	seen := make(map[int]bool)
	parts := strings.Split(field, ",")
	for _, part := range parts {
		if part == "" {
			return nil, fmt.Errorf("empty list segment")
		}
		step := 1
		rangePart := part
		if idx := strings.IndexByte(part, '/'); idx != -1 {
			if strings.Count(part, "/") > 1 {
				return nil, fmt.Errorf("invalid step syntax %q", part)
			}
			rangePart = part[:idx]
			stepStr := part[idx+1:]
			s, err := strconv.Atoi(stepStr)
			if err != nil || s <= 0 {
				return nil, fmt.Errorf("step must be a positive integer in %q", part)
			}
			step = s
		}

		var start, end int
		switch {
		case rangePart == "*":
			start = minVal
			end = maxVal
			if isDOW {
				end = 6
			}
		case strings.Contains(rangePart, "-"):
			bounds := strings.Split(rangePart, "-")
			if len(bounds) != 2 || bounds[0] == "" || bounds[1] == "" {
				return nil, fmt.Errorf("invalid range %q", rangePart)
			}
			var err error
			start, err = parseAtom(bounds[0], minVal, maxVal, names)
			if err != nil {
				return nil, err
			}
			end, err = parseAtom(bounds[1], minVal, maxVal, names)
			if err != nil {
				return nil, err
			}
			// Allow MON-SUN in named DOW where SUN parsed as 0 -> treat upper bound as 7.
			if isDOW && end == 0 && start > 0 && strings.EqualFold(bounds[1], "SUN") {
				end = 7
			}
			if start > end {
				return nil, fmt.Errorf("range start %d exceeds end %d in %q", start, end, rangePart)
			}
		default:
			v, err := parseAtom(rangePart, minVal, maxVal, names)
			if err != nil {
				return nil, err
			}
			start = v
			if strings.Contains(part, "/") {
				end = maxVal
				if isDOW && start < 7 {
					end = 6
				}
			} else {
				end = v
			}
		}

		for v := start; v <= end; v += step {
			norm := v
			if isDOW && norm == 7 {
				norm = 0
			}
			seen[norm] = true
		}
	}

	out := make([]int, 0, len(seen))
	for v := range seen {
		out = append(out, v)
	}
	sort.Ints(out)
	return out, nil
}

func parseAtom(tok string, minVal, maxVal int, names map[string]int) (int, error) {
	if names != nil {
		if v, ok := names[strings.ToUpper(tok)]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(tok)
	if err != nil {
		return 0, fmt.Errorf("invalid token %q", tok)
	}
	if v < minVal || v > maxVal {
		return 0, fmt.Errorf("value %d out of bounds [%d..%d]", v, minVal, maxVal)
	}
	return v, nil
}

// MatchesDay implements POSIX / Vixie cron day matching:
// when both DOM and DOW are restricted (neither is '*'), a day matches if either matches.
func (e *Expr) MatchesDay(month time.Month, dom int, dow time.Weekday) bool {
	if !e.Months[int(month)] {
		return false
	}
	domMatch := e.DOM[dom]
	dowMatch := e.DOW[int(dow)]
	if !e.DOMWildcard && !e.DOWWildcard {
		return domMatch || dowMatch
	}
	return domMatch && dowMatch
}

// UsesTopOfHour returns true if minute 0 is the sole or primary firing minute.
func (e *Expr) UsesTopOfHour() bool {
	return len(e.MinuteValues) == 1 && e.MinuteValues[0] == 0
}

// Simulate computes all firing timestamps in [startUTC, endUTC) when evaluated in loc,
// capturing any Spring-Forward skipped runs and Fall-Back ambiguous double windows.
func (e *Expr) Simulate(startUTC, endUTC time.Time, loc *time.Location) Simulation {
	if loc == nil {
		loc = time.UTC
	}
	startUTC = startUTC.UTC().Truncate(time.Minute)
	endUTC = endUTC.UTC().Truncate(time.Minute)
	if !endUTC.After(startUTC) {
		return Simulation{}
	}

	startLocal := startUTC.In(loc)
	endLocal := endUTC.In(loc)

	// Step by calendar date using a pure UTC date cursor so DST never skips or repeats a calendar day.
	cursor := time.Date(startLocal.Year(), startLocal.Month(), startLocal.Day(), 0, 0, 0, 0, time.UTC)
	lastDay := time.Date(endLocal.Year(), endLocal.Month(), endLocal.Day(), 0, 0, 0, 0, time.UTC)

	var sim Simulation
	tzName := loc.String()

	for !cursor.After(lastDay) {
		y, m, d := cursor.Year(), cursor.Month(), cursor.Day()
		wd := cursor.Weekday()
		cursor = cursor.AddDate(0, 0, 1)

		if !e.MatchesDay(m, d, wd) {
			continue
		}

		// Fast path: check whether a UTC offset transition can occur anywhere near this local date.
		if loc == time.UTC || !dayHasOffsetTransition(y, m, d, loc) {
			for _, hr := range e.HourValues {
				for _, mn := range e.MinuteValues {
					inst := time.Date(y, m, d, hr, mn, 0, 0, loc).UTC()
					if !inst.Before(startUTC) && inst.Before(endUTC) {
						sim.Occurrences = append(sim.Occurrences, inst)
					}
				}
			}
			continue
		}

		// Transition-day exact path: bucket all real UTC minutes that map to local date (y, m, d).
		type hm struct{ h, m int }
		buckets := make(map[hm][]time.Time, 64)
		probeStart := time.Date(y, m, d, 12, 0, 0, 0, loc).UTC().Add(-16 * time.Hour).Truncate(time.Minute)
		probeEnd := probeStart.Add(34 * time.Hour)
		for u := probeStart; !u.After(probeEnd); u = u.Add(time.Minute) {
			lt := u.In(loc)
			if lt.Year() == y && lt.Month() == m && lt.Day() == d {
				key := hm{lt.Hour(), lt.Minute()}
				buckets[key] = append(buckets[key], u)
			}
		}

		for _, hr := range e.HourValues {
			for _, mn := range e.MinuteValues {
				instants := buckets[hm{hr, mn}]
				localLabel := fmt.Sprintf("%04d-%02d-%02d %02d:%02d", y, int(m), d, hr, mn)
				switch len(instants) {
				case 0:
					// Check whether the surrounding day window falls inside [startUTC, endUTC).
					approx := time.Date(y, m, d, hr, mn, 0, 0, loc).UTC()
					if !approx.Before(startUTC) && approx.Before(endUTC) {
						sim.Hazards = append(sim.Hazards, DSTHazard{
							Kind:      DSTSkipped,
							LocalWall: localLabel,
							TimeZone:  tzName,
						})
					}
				case 1:
					u := instants[0]
					if !u.Before(startUTC) && u.Before(endUTC) {
						sim.Occurrences = append(sim.Occurrences, u)
					}
				default:
					// Vixie cron and Kubernetes CronJob fire on the first occurrence during fall-back
					// (or risk duplicate execution on naive schedulers). Record first occurrence in
					// timeline and surface an explicit DST repeat hazard with both UTC instants.
					u0 := instants[0]
					u1 := instants[1]
					if !u0.Before(startUTC) && u0.Before(endUTC) {
						sim.Occurrences = append(sim.Occurrences, u0)
						sim.Hazards = append(sim.Hazards, DSTHazard{
							Kind:      DSTRepeated,
							LocalWall: localLabel,
							TimeZone:  tzName,
							UTCFirst:  u0.Format(time.RFC3339),
							UTCSecond: u1.Format(time.RFC3339),
						})
					} else if !u1.Before(startUTC) && u1.Before(endUTC) {
						sim.Occurrences = append(sim.Occurrences, u1)
					}
				}
			}
		}
	}

	sort.Slice(sim.Occurrences, func(i, j int) bool {
		return sim.Occurrences[i].Before(sim.Occurrences[j])
	})
	return sim
}

func dayHasOffsetTransition(y int, m time.Month, d int, loc *time.Location) bool {
	noon := time.Date(y, m, d, 12, 0, 0, 0, loc)
	before := noon.Add(-15 * time.Hour).In(loc)
	after := noon.Add(15 * time.Hour).In(loc)
	_, off1 := before.Zone()
	_, offMid := noon.Zone()
	_, off2 := after.Zone()
	return off1 != offMid || offMid != off2
}
