// Package diff compares two sets of cron schedules across a multi-month simulation
// horizon, quantifying shifted timestamps, DST anomalies, observer wall-clock drift,
// and cross-job minute collisions.
package diff

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/liquidmonks/cronshift-diff/internal/cronexpr"
	"github.com/liquidmonks/cronshift-diff/internal/manifest"
)

// ChangeKind classifies how a schedule changed between old and new manifests.
type ChangeKind string

const (
	ChangeAdded     ChangeKind = "ADDED"
	ChangeRemoved   ChangeKind = "REMOVED"
	ChangeModified  ChangeKind = "MODIFIED"
	ChangeUnchanged ChangeKind = "UNCHANGED"
)

// Options configures a schedule diff simulation.
type Options struct {
	StartUTC        time.Time
	Days            int
	ObserverTZ      string
	CollisionWindow time.Duration
}

// SampleShift shows one concrete before/after firing timestamp pair.
type SampleShift struct {
	OldUTC      string `json:"old_utc"`
	NewUTC      string `json:"new_utc"`
	Delta       string `json:"delta"`
	OldObserver string `json:"old_observer,omitempty"`
	NewObserver string `json:"new_observer,omitempty"`
}

// ScheduleChange records the diff and simulation metrics for a single scheduled job.
type ScheduleChange struct {
	Kind         ChangeKind     `json:"kind"`
	Key          string         `json:"key"`
	Name         string         `json:"name"`
	Format       string         `json:"format"`
	OldCron      string         `json:"old_cron,omitempty"`
	NewCron      string         `json:"new_cron,omitempty"`
	OldTimeZone  string         `json:"old_timezone,omitempty"`
	NewTimeZone  string         `json:"new_timezone,omitempty"`
	OldSuspended bool           `json:"old_suspended,omitempty"`
	NewSuspended bool           `json:"new_suspended,omitempty"`
	OldRuns      int            `json:"old_runs"`
	NewRuns      int            `json:"new_runs"`
	RunDelta     int            `json:"run_delta"`
	ShiftSummary string         `json:"shift_summary,omitempty"`
	NextNewUTC   string         `json:"next_new_utc,omitempty"`
	Samples      []SampleShift  `json:"samples,omitempty"`
}

// JobDSTHazard attaches a DST anomaly to a specific scheduled job.
type JobDSTHazard struct {
	JobKey     string                 `json:"job_key"`
	JobName    string                 `json:"job_name"`
	Cron       string                 `json:"cron"`
	Kind       cronexpr.DSTHazardKind `json:"kind"`
	LocalWall  string                 `json:"local_wall"`
	TimeZone   string                 `json:"timezone"`
	UTCFirst   string                 `json:"utc_first,omitempty"`
	UTCSecond  string                 `json:"utc_second,omitempty"`
	Introduced bool                   `json:"introduced"`
}

// ObserverDrift reports when a UTC-anchored schedule shifts wall-clock hours in an observer timezone across DST.
type ObserverDrift struct {
	JobKey         string   `json:"job_key"`
	JobName        string   `json:"job_name"`
	Cron           string   `json:"cron"`
	ObserverTZ     string   `json:"observer_tz"`
	LocalClockSet  []string `json:"local_clock_set"`
	FirstShiftDate string   `json:"first_shift_date"`
}

// CollisionGroup summarizes repeated minute collisions between two or more active jobs.
type CollisionGroup struct {
	Jobs       []string `json:"jobs"`
	Count      int      `json:"count"`
	FirstUTC   string   `json:"first_utc"`
	Window     string   `json:"window"`
	Introduced bool     `json:"introduced"`
}

// QueueAdvisory warns about GitHub Actions top-of-hour (:00) cron queue hotspots.
type QueueAdvisory struct {
	JobKey     string `json:"job_key"`
	JobName    string `json:"job_name"`
	Cron       string `json:"cron"`
	Message    string `json:"message"`
	Introduced bool   `json:"introduced"`
}

// Summary aggregates top-level counts for CI policy gates and human receipts.
type Summary struct {
	Days                  int `json:"days"`
	OldSchedules          int `json:"old_schedules"`
	NewSchedules          int `json:"new_schedules"`
	Added                 int `json:"added"`
	Removed               int `json:"removed"`
	Modified              int `json:"modified"`
	Unchanged             int `json:"unchanged"`
	DSTHazards            int `json:"dst_hazards"`
	IntroducedDSTHazards  int `json:"introduced_dst_hazards"`
	CollisionGroups       int `json:"collision_groups"`
	IntroducedCollisions  int `json:"introduced_collisions"`
	TotalCollidingEvents  int `json:"total_colliding_events"`
	ObserverDrifts        int `json:"observer_drifts"`
	QueueAdvisories       int `json:"queue_advisories"`
}

// Report is the complete output of a cronshift-diff comparison.
type Report struct {
	WindowStartUTC  string           `json:"window_start_utc"`
	WindowEndUTC    string           `json:"window_end_utc"`
	ObserverTZ      string           `json:"observer_tz"`
	Summary         Summary          `json:"summary"`
	Changes         []ScheduleChange `json:"changes"`
	DSTHazards      []JobDSTHazard   `json:"dst_hazards,omitempty"`
	ObserverDrifts  []ObserverDrift  `json:"observer_drifts,omitempty"`
	Collisions      []CollisionGroup `json:"collisions,omitempty"`
	QueueAdvisories []QueueAdvisory  `json:"queue_advisories,omitempty"`
}

type evaluatedJob struct {
	entry manifest.Entry
	expr  *cronexpr.Expr
	loc   *time.Location
	sim   cronexpr.Simulation
}

// Compare diffs oldEntries and newEntries across opts.Days starting at opts.StartUTC.
func Compare(oldEntries, newEntries []manifest.Entry, opts Options) (*Report, error) {
	days := opts.Days
	if days <= 0 {
		days = 400
	}
	startUTC := opts.StartUTC
	if startUTC.IsZero() {
		now := time.Now().UTC()
		startUTC = now.Truncate(time.Minute).Add(time.Minute)
	} else {
		startUTC = startUTC.UTC().Truncate(time.Minute)
	}
	endUTC := startUTC.Add(time.Duration(days) * 24 * time.Hour)

	obsName := strings.TrimSpace(opts.ObserverTZ)
	if obsName == "" {
		obsName = "UTC"
	}
	obsLoc, err := time.LoadLocation(obsName)
	if err != nil {
		return nil, fmt.Errorf("invalid observer timezone %q: %w", obsName, err)
	}
	if opts.CollisionWindow < 0 {
		return nil, fmt.Errorf("collision window cannot be negative")
	}

	oldEval, err := evaluateAll(oldEntries, startUTC, endUTC)
	if err != nil {
		return nil, fmt.Errorf("old manifest: %w", err)
	}
	newEval, err := evaluateAll(newEntries, startUTC, endUTC)
	if err != nil {
		return nil, fmt.Errorf("new manifest: %w", err)
	}

	pairs := pairEntries(oldEval, newEval)

	rep := &Report{
		WindowStartUTC: startUTC.Format(time.RFC3339),
		WindowEndUTC:   endUTC.Format(time.RFC3339),
		ObserverTZ:     obsLoc.String(),
		Summary: Summary{
			Days:         days,
			OldSchedules: len(oldEval),
			NewSchedules: len(newEval),
		},
	}

	oldHazardSet := make(map[string]bool)
	for _, oj := range oldEval {
		for _, h := range oj.sim.Hazards {
			oldHazardSet[fmt.Sprintf("%s|%s|%s", oj.entry.Key, h.Kind, h.LocalWall)] = true
		}
	}

	oldTopOfHour := make(map[string]bool)
	for _, oj := range oldEval {
		if oj.entry.Format == manifest.FormatGitHub && oj.expr.UsesTopOfHour() {
			oldTopOfHour[oj.entry.Key] = true
		}
	}

	for _, p := range pairs {
		ch := buildChange(p, obsLoc)
		rep.Changes = append(rep.Changes, ch)
		switch ch.Kind {
		case ChangeAdded:
			rep.Summary.Added++
		case ChangeRemoved:
			rep.Summary.Removed++
		case ChangeModified:
			rep.Summary.Modified++
		case ChangeUnchanged:
			rep.Summary.Unchanged++
		}
	}

	// Collect DST hazards, observer wall-clock drift, and top-of-hour advisories on active new schedules.
	for _, nj := range newEval {
		if nj.entry.Suspended {
			continue
		}
		for _, h := range nj.sim.Hazards {
			sig := fmt.Sprintf("%s|%s|%s", nj.entry.Key, h.Kind, h.LocalWall)
			intro := !oldHazardSet[sig]
			rep.DSTHazards = append(rep.DSTHazards, JobDSTHazard{
				JobKey:     nj.entry.Key,
				JobName:    nj.entry.Name,
				Cron:       nj.entry.Cron,
				Kind:       h.Kind,
				LocalWall:  h.LocalWall,
				TimeZone:   h.TimeZone,
				UTCFirst:   h.UTCFirst,
				UTCSecond:  h.UTCSecond,
				Introduced: intro,
			})
			if intro {
				rep.Summary.IntroducedDSTHazards++
			}
		}

		if obsLoc != time.UTC && nj.loc == time.UTC && len(nj.sim.Occurrences) > 1 {
			if drift, ok := detectObserverDrift(nj, obsLoc); ok {
				rep.ObserverDrifts = append(rep.ObserverDrifts, drift)
			}
		}

		if nj.entry.Format == manifest.FormatGitHub && nj.expr.UsesTopOfHour() {
			intro := !oldTopOfHour[nj.entry.Key]
			rep.QueueAdvisories = append(rep.QueueAdvisories, QueueAdvisory{
				JobKey:     nj.entry.Key,
				JobName:    nj.entry.Name,
				Cron:       nj.entry.Cron,
				Message:    "Fires at minute :00 UTC — peak GitHub Actions runner queue congestion window",
				Introduced: intro,
			})
		}
	}

	oldCollisions := computeCollisions(oldEval, opts.CollisionWindow)
	oldColSet := make(map[string]bool, len(oldCollisions))
	for _, c := range oldCollisions {
		oldColSet[strings.Join(c.Jobs, " + ")] = true
	}

	newCollisions := computeCollisions(newEval, opts.CollisionWindow)
	for i := range newCollisions {
		sig := strings.Join(newCollisions[i].Jobs, " + ")
		if !oldColSet[sig] {
			newCollisions[i].Introduced = true
			rep.Summary.IntroducedCollisions++
		}
		rep.Summary.TotalCollidingEvents += newCollisions[i].Count
	}
	rep.Collisions = newCollisions

	rep.Summary.DSTHazards = len(rep.DSTHazards)
	rep.Summary.CollisionGroups = len(rep.Collisions)
	rep.Summary.ObserverDrifts = len(rep.ObserverDrifts)
	rep.Summary.QueueAdvisories = len(rep.QueueAdvisories)
	return rep, nil
}

func evaluateAll(entries []manifest.Entry, startUTC, endUTC time.Time) ([]evaluatedJob, error) {
	out := make([]evaluatedJob, 0, len(entries))
	for _, e := range entries {
		expr, err := cronexpr.Parse(e.Cron)
		if err != nil {
			return nil, fmt.Errorf("%s (%s): %w", e.Name, e.Source, err)
		}
		tz := e.TimeZone
		if tz == "" {
			tz = "UTC"
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return nil, fmt.Errorf("%s (%s): invalid timezone %q: %w", e.Name, e.Source, tz, err)
		}
		var sim cronexpr.Simulation
		if !e.Suspended {
			sim = expr.Simulate(startUTC, endUTC, loc)
		}
		out = append(out, evaluatedJob{
			entry: e,
			expr:  expr,
			loc:   loc,
			sim:   sim,
		})
	}
	return out, nil
}

type jobPair struct {
	old *evaluatedJob
	new *evaluatedJob
}

func pairEntries(oldJobs, newJobs []evaluatedJob) []jobPair {
	usedOld := make([]bool, len(oldJobs))
	usedNew := make([]bool, len(newJobs))
	var pairs []jobPair

	// Pass 1: exact Key + Cron + TimeZone + Suspended match -> UNCHANGED.
	for ni := range newJobs {
		for oi := range oldJobs {
			if usedOld[oi] {
				continue
			}
			if oldJobs[oi].entry.Key == newJobs[ni].entry.Key &&
				oldJobs[oi].entry.Cron == newJobs[ni].entry.Cron &&
				oldJobs[oi].entry.TimeZone == newJobs[ni].entry.TimeZone &&
				oldJobs[oi].entry.Suspended == newJobs[ni].entry.Suspended {
				usedOld[oi] = true
				usedNew[ni] = true
				o, n := oldJobs[oi], newJobs[ni]
				pairs = append(pairs, jobPair{old: &o, new: &n})
				break
			}
		}
	}

	// Pass 2: same logical Key (e.g. k8s:ns/name, github:workflow#1, crontab:cmd) -> MODIFIED.
	for ni := range newJobs {
		if usedNew[ni] {
			continue
		}
		for oi := range oldJobs {
			if usedOld[oi] {
				continue
			}
			if oldJobs[oi].entry.Key == newJobs[ni].entry.Key {
				usedOld[oi] = true
				usedNew[ni] = true
				o, n := oldJobs[oi], newJobs[ni]
				pairs = append(pairs, jobPair{old: &o, new: &n})
				break
			}
		}
	}

	// Pass 3: single remaining entry in a single-file diff (e.g. old.yml vs new.yml with different filenames).
	remOld := remainingIndices(usedOld)
	remNew := remainingIndices(usedNew)
	if len(oldJobs) == 1 && len(newJobs) == 1 && len(remOld) == 1 && len(remNew) == 1 &&
		oldJobs[0].entry.Format == newJobs[0].entry.Format {
		usedOld[0] = true
		usedNew[0] = true
		o, n := oldJobs[0], newJobs[0]
		pairs = append(pairs, jobPair{old: &o, new: &n})
	}

	for oi := range oldJobs {
		if !usedOld[oi] {
			o := oldJobs[oi]
			pairs = append(pairs, jobPair{old: &o})
		}
	}
	for ni := range newJobs {
		if !usedNew[ni] {
			n := newJobs[ni]
			pairs = append(pairs, jobPair{new: &n})
		}
	}

	sort.SliceStable(pairs, func(i, j int) bool {
		order := func(p jobPair) int {
			switch {
			case p.old != nil && p.new != nil && !entriesEqual(p.old.entry, p.new.entry):
				return 0 // MODIFIED first
			case p.old == nil:
				return 1 // ADDED
			case p.new == nil:
				return 2 // REMOVED
			default:
				return 3 // UNCHANGED
			}
		}
		oi, oj := order(pairs[i]), order(pairs[j])
		if oi != oj {
			return oi < oj
		}
		return pairKey(pairs[i]) < pairKey(pairs[j])
	})
	return pairs
}

func remainingIndices(used []bool) []int {
	var out []int
	for i, u := range used {
		if !u {
			out = append(out, i)
		}
	}
	return out
}

func entriesEqual(a, b manifest.Entry) bool {
	return a.Cron == b.Cron && a.TimeZone == b.TimeZone && a.Suspended == b.Suspended
}

func pairKey(p jobPair) string {
	if p.new != nil {
		return p.new.entry.Key
	}
	return p.old.entry.Key
}

func buildChange(p jobPair, obsLoc *time.Location) ScheduleChange {
	switch {
	case p.old == nil:
		n := p.new
		next := ""
		if len(n.sim.Occurrences) > 0 {
			next = n.sim.Occurrences[0].Format("2006-01-02 15:04 UTC")
		}
		return ScheduleChange{
			Kind:         ChangeAdded,
			Key:          n.entry.Key,
			Name:         n.entry.Name,
			Format:       string(n.entry.Format),
			NewCron:      n.entry.Cron,
			NewTimeZone:  n.entry.TimeZone,
			NewSuspended: n.entry.Suspended,
			NewRuns:      len(n.sim.Occurrences),
			RunDelta:     len(n.sim.Occurrences),
			ShiftSummary: fmt.Sprintf("+%d runs", len(n.sim.Occurrences)),
			NextNewUTC:   next,
		}
	case p.new == nil:
		o := p.old
		return ScheduleChange{
			Kind:         ChangeRemoved,
			Key:          o.entry.Key,
			Name:         o.entry.Name,
			Format:       string(o.entry.Format),
			OldCron:      o.entry.Cron,
			OldTimeZone:  o.entry.TimeZone,
			OldSuspended: o.entry.Suspended,
			OldRuns:      len(o.sim.Occurrences),
			RunDelta:     -len(o.sim.Occurrences),
			ShiftSummary: fmt.Sprintf("-%d runs", len(o.sim.Occurrences)),
		}
	default:
		o, n := p.old, p.new
		kind := ChangeUnchanged
		if !entriesEqual(o.entry, n.entry) {
			kind = ChangeModified
		}
		next := ""
		if len(n.sim.Occurrences) > 0 {
			next = n.sim.Occurrences[0].Format("2006-01-02 15:04 UTC")
		}
		ch := ScheduleChange{
			Kind:         kind,
			Key:          n.entry.Key,
			Name:         n.entry.Name,
			Format:       string(n.entry.Format),
			OldCron:      o.entry.Cron,
			NewCron:      n.entry.Cron,
			OldTimeZone:  o.entry.TimeZone,
			NewTimeZone:  n.entry.TimeZone,
			OldSuspended: o.entry.Suspended,
			NewSuspended: n.entry.Suspended,
			OldRuns:      len(o.sim.Occurrences),
			NewRuns:      len(n.sim.Occurrences),
			RunDelta:     len(n.sim.Occurrences) - len(o.sim.Occurrences),
			NextNewUTC:   next,
		}
		if kind == ChangeModified {
			ch.ShiftSummary, ch.Samples = summarizeModification(o, n, obsLoc)
		} else {
			ch.ShiftSummary = "unchanged"
		}
		return ch
	}
}

func summarizeModification(o, n *evaluatedJob, obsLoc *time.Location) (string, []SampleShift) {
	if n.entry.Suspended && !o.entry.Suspended {
		return "suspended (0 active runs)", nil
	}
	if !n.entry.Suspended && o.entry.Suspended {
		return fmt.Sprintf("resumed (+%d runs)", len(n.sim.Occurrences)), nil
	}
	if len(o.sim.Occurrences) == 0 || len(n.sim.Occurrences) == 0 {
		return fmt.Sprintf("runs %d -> %d", len(o.sim.Occurrences), len(n.sim.Occurrences)), nil
	}

	limit := len(o.sim.Occurrences)
	if len(n.sim.Occurrences) < limit {
		limit = len(n.sim.Occurrences)
	}
	maxSamples := 3
	if limit < maxSamples {
		maxSamples = limit
	}

	samples := make([]SampleShift, 0, maxSamples)
	for i := 0; i < maxSamples; i++ {
		ot := o.sim.Occurrences[i]
		nt := n.sim.Occurrences[i]
		s := SampleShift{
			OldUTC: ot.Format("2006-01-02 15:04 UTC"),
			NewUTC: nt.Format("2006-01-02 15:04 UTC"),
			Delta:  formatSignedDuration(nt.Sub(ot)),
		}
		if obsLoc != time.UTC {
			s.OldObserver = ot.In(obsLoc).Format("15:04 MST")
			s.NewObserver = nt.In(obsLoc).Format("15:04 MST")
		}
		samples = append(samples, s)
	}

	// If run counts match closely across 400 days (e.g. within 2 runs due to boundary or DST skip),
	// pair each old occurrence with its nearest new occurrence (within 18h) so a DST-skipped day
	// does not shift all subsequent indices by 24 hours.
	countDiff := len(n.sim.Occurrences) - len(o.sim.Occurrences)
	if countDiff < 0 {
		countDiff = -countDiff
	}
	if countDiff <= 2 {
		var deltas []time.Duration
		ni := 0
		for _, ot := range o.sim.Occurrences {
			for ni+1 < len(n.sim.Occurrences) &&
				absDuration(n.sim.Occurrences[ni+1].Sub(ot)) <= absDuration(n.sim.Occurrences[ni].Sub(ot)) {
				ni++
			}
			if ni < len(n.sim.Occurrences) {
				d := n.sim.Occurrences[ni].Sub(ot)
				if absDuration(d) <= 18*time.Hour {
					deltas = append(deltas, d)
				}
			}
		}
		if len(deltas) > 0 {
			sort.Slice(deltas, func(i, j int) bool { return deltas[i] < deltas[j] })
			med := deltas[len(deltas)/2]
			suffix := ""
			if len(n.sim.Occurrences) < len(o.sim.Occurrences) {
				suffix = fmt.Sprintf(" (%d DST skip)", len(o.sim.Occurrences)-len(n.sim.Occurrences))
			}
			if deltas[0] == deltas[len(deltas)-1] {
				return fmt.Sprintf("shifted %s%s", formatSignedDuration(med), suffix), samples
			}
			return fmt.Sprintf("shifted %s .. %s (DST-varying)%s", formatSignedDuration(deltas[0]), formatSignedDuration(deltas[len(deltas)-1]), suffix), samples
		}
	}

	return fmt.Sprintf("cadence %d -> %d runs (%+d)", len(o.sim.Occurrences), len(n.sim.Occurrences), len(n.sim.Occurrences)-len(o.sim.Occurrences)), samples
}

func absDuration(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

func formatSignedDuration(d time.Duration) string {
	if d == 0 {
		return "0m"
	}
	sign := "+"
	if d < 0 {
		sign = "-"
		d = -d
	}
	hrs := int(d / time.Hour)
	mins := int((d % time.Hour) / time.Minute)
	if hrs > 0 && mins > 0 {
		return fmt.Sprintf("%s%dh%02dm", sign, hrs, mins)
	}
	if hrs > 0 {
		return fmt.Sprintf("%s%dh", sign, hrs)
	}
	return fmt.Sprintf("%s%dm", sign, mins)
}

func detectObserverDrift(job evaluatedJob, obsLoc *time.Location) (ObserverDrift, bool) {
	// Track offset changes across occurrences so even hourly/15-min UTC crons detect local DST wall-clock drift.
	seenClockZones := make(map[string]bool)
	var ordered []string
	_, firstOffset := job.sim.Occurrences[0].In(obsLoc).Zone()
	firstShiftDate := ""

	// Limit distinct clock labels for high-frequency crons while checking offset shift accurately.
	sampleCap := len(job.expr.HourValues) <= 4 && len(job.expr.MinuteValues) <= 4

	for _, u := range job.sim.Occurrences {
		lt := u.In(obsLoc)
		zone, off := lt.Zone()
		if off != firstOffset && firstShiftDate == "" {
			firstShiftDate = lt.Format("2006-01-02")
		}
		if sampleCap {
			lbl := fmt.Sprintf("%02d:%02d %s", lt.Hour(), lt.Minute(), zone)
			if !seenClockZones[lbl] {
				seenClockZones[lbl] = true
				ordered = append(ordered, lbl)
			}
		} else {
			lbl := fmt.Sprintf("UTC%+d (%s)", off/3600, zone)
			if !seenClockZones[lbl] {
				seenClockZones[lbl] = true
				ordered = append(ordered, lbl)
			}
		}
	}

	if firstShiftDate == "" {
		return ObserverDrift{}, false
	}
	return ObserverDrift{
		JobKey:         job.entry.Key,
		JobName:        job.entry.Name,
		Cron:           job.entry.Cron,
		ObserverTZ:     obsLoc.String(),
		LocalClockSet:  ordered,
		FirstShiftDate: firstShiftDate,
	}, true
}

type timedEvent struct {
	ts      time.Time
	jobName string
}

func computeCollisions(jobs []evaluatedJob, window time.Duration) []CollisionGroup {
	var events []timedEvent
	for _, j := range jobs {
		if j.entry.Suspended {
			continue
		}
		label := fmt.Sprintf("%s (%s)", j.entry.Name, j.entry.Format)
		for _, ts := range j.sim.Occurrences {
			events = append(events, timedEvent{ts: ts, jobName: label})
		}
	}
	if len(events) < 2 {
		return nil
	}
	sort.Slice(events, func(i, j int) bool {
		if !events[i].ts.Equal(events[j].ts) {
			return events[i].ts.Before(events[j].ts)
		}
		return events[i].jobName < events[j].jobName
	})

	type groupStat struct {
		jobs     []string
		count    int
		firstUTC time.Time
	}
	stats := make(map[string]*groupStat)

	if window == 0 {
		// Exact-minute bucket fast path.
		i := 0
		for i < len(events) {
			j := i + 1
			for j < len(events) && events[j].ts.Equal(events[i].ts) {
				j++
			}
			if j-i >= 2 {
				names := uniqueSortedNames(events[i:j])
				if len(names) >= 2 {
					sig := strings.Join(names, " + ")
					st, ok := stats[sig]
					if !ok {
						st = &groupStat{jobs: names, firstUTC: events[i].ts}
						stats[sig] = st
					}
					st.count++
				}
			}
			i = j
		}
	} else {
		// Sliding window [events[i].ts, events[i].ts + window] anchored at distinct start timestamps.
		i := 0
		for i < len(events) {
			anchor := events[i].ts
			end := anchor.Add(window)
			k := i
			for k < len(events) && !events[k].ts.After(end) {
				k++
			}
			names := uniqueSortedNames(events[i:k])
			if len(names) >= 2 {
				sig := strings.Join(names, " + ")
				st, ok := stats[sig]
				if !ok {
					st = &groupStat{jobs: names, firstUTC: anchor}
					stats[sig] = st
				}
				st.count++
			}
			// Advance past all events sharing this exact anchor minute.
			for i < len(events) && events[i].ts.Equal(anchor) {
				i++
			}
		}
	}

	winLabel := "exact minute"
	if window > 0 {
		winLabel = window.String()
	}

	out := make([]CollisionGroup, 0, len(stats))
	for _, st := range stats {
		out = append(out, CollisionGroup{
			Jobs:     st.jobs,
			Count:    st.count,
			FirstUTC: st.firstUTC.Format("2006-01-02 15:04 UTC"),
			Window:   winLabel,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].FirstUTC < out[j].FirstUTC
	})
	return out
}

func uniqueSortedNames(ev []timedEvent) []string {
	seen := make(map[string]bool, len(ev))
	var out []string
	for _, e := range ev {
		if !seen[e.jobName] {
			seen[e.jobName] = true
			out = append(out, e.jobName)
		}
	}
	sort.Strings(out)
	return out
}
