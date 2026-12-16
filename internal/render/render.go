// Package render formats cronshift-diff reports as plain terminal tables,
// structured JSON, and standalone SVG terminal cards.
package render

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"strings"

	"github.com/liquidmonks/cronshift-diff/internal/cronexpr"
	"github.com/liquidmonks/cronshift-diff/internal/diff"
)

// Version is the semantic release version displayed in CLI and SVG headers.
const Version = "0.1.0"

// JSON serializes a Report with 2-space indentation.
func JSON(rep *diff.Report) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(rep); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Terminal formats a human-readable schedule diff and DST/collision audit.
func Terminal(rep *diff.Report, color bool, failed bool, failReasons []string) string {
	var b strings.Builder

	cReset, cBold, cDim, cRed, cGreen, cYellow, cCyan := "", "", "", "", "", "", ""
	if color {
		cReset = "\033[0m"
		cBold = "\033[1m"
		cDim = "\033[2m"
		cRed = "\033[31m"
		cGreen = "\033[32m"
		cYellow = "\033[33m"
		cCyan = "\033[36m"
	}

	fmt.Fprintf(&b, "%scronshift-diff v%s%s %s— %d-day horizon (%s .. %s) · observer %s%s\n\n",
		cBold, Version, cReset, cDim,
		rep.Summary.Days,
		shortDate(rep.WindowStartUTC),
		shortDate(rep.WindowEndUTC),
		rep.ObserverTZ,
		cReset,
	)

	fmt.Fprintf(&b, "%-10s  %-28s  %-8s  %-29s  %s\n", "CHANGE", "JOB", "FORMAT", "SCHEDULE (TZ)", "IMPACT")
	b.WriteString(strings.Repeat("─", 98) + "\n")

	for _, ch := range rep.Changes {
		badgeColor := cDim
		switch ch.Kind {
		case diff.ChangeModified:
			badgeColor = cYellow
		case diff.ChangeAdded:
			badgeColor = cGreen
		case diff.ChangeRemoved:
			badgeColor = cRed
		}

		schedCol := formatScheduleColumn(ch)
		fmt.Fprintf(&b, "%s%-10s%s  %-28s  %-8s  %-29s  %s\n",
			badgeColor, string(ch.Kind), cReset,
			clip(ch.Name, 28),
			clip(ch.Format, 8),
			clip(schedCol, 29),
			ch.ShiftSummary,
		)
		for _, s := range ch.Samples {
			obsNote := ""
			if s.OldObserver != "" && s.NewObserver != "" {
				obsNote = fmt.Sprintf("  [%s -> %s]", s.OldObserver, s.NewObserver)
			}
			fmt.Fprintf(&b, "            %s↳ %s -> %s (%s)%s%s\n",
				cDim, s.OldUTC, s.NewUTC, s.Delta, obsNote, cReset)
		}
	}

	if len(rep.DSTHazards) > 0 {
		fmt.Fprintf(&b, "\n%sDaylight Saving Time Hazards (%d):%s\n", cBold, len(rep.DSTHazards), cReset)
		for _, h := range rep.DSTHazards {
			tag := "[existing]"
			col := cYellow
			if h.Introduced {
				tag = "[NEW]"
				col = cRed
			}
			switch h.Kind {
			case cronexpr.DSTSkipped:
				fmt.Fprintf(&b, "  %s%-10s%s %-26s %s %s — wall-clock skipped during spring-forward\n",
					col, tag, cReset, clip(h.JobName, 26), h.LocalWall, h.TimeZone)
			case cronexpr.DSTRepeated:
				fmt.Fprintf(&b, "  %s%-10s%s %-26s %s %s — repeats twice (%s & %s)\n",
					col, tag, cReset, clip(h.JobName, 26), h.LocalWall, h.TimeZone, h.UTCFirst, h.UTCSecond)
			}
		}
	}

	if len(rep.ObserverDrifts) > 0 {
		fmt.Fprintf(&b, "\n%sUTC-to-Local Observer Wall-Clock Drift (%s):%s\n", cBold, rep.ObserverTZ, cReset)
		for _, d := range rep.ObserverDrifts {
			fmt.Fprintf(&b, "  %s•%s %-26s (`%s` UTC) shifts local clock [%s] starting %s\n",
				cCyan, cReset, clip(d.JobName, 26), d.Cron, strings.Join(d.LocalClockSet, " ↔ "), d.FirstShiftDate)
		}
	}

	if len(rep.Collisions) > 0 {
		fmt.Fprintf(&b, "\n%sCross-Schedule Minute Collisions (%d group(s)):%s\n", cBold, len(rep.Collisions), cReset)
		for _, c := range rep.Collisions {
			tag := "[existing]"
			col := cYellow
			if c.Introduced {
				tag = "[NEW]"
				col = cRed
			}
			fmt.Fprintf(&b, "  %s%-10s%s %dx overlap (%s, first %s): %s\n",
				col, tag, cReset, c.Count, c.Window, c.FirstUTC, strings.Join(c.Jobs, " + "))
		}
	}

	if len(rep.QueueAdvisories) > 0 {
		fmt.Fprintf(&b, "\n%sRunner Queue Hotspot Advisories (%d):%s\n", cBold, len(rep.QueueAdvisories), cReset)
		for _, q := range rep.QueueAdvisories {
			fmt.Fprintf(&b, "  %s•%s %-26s (`%s`): %s\n", cYellow, cReset, clip(q.JobName, 26), q.Cron, q.Message)
		}
	}

	b.WriteString("\n" + strings.Repeat("─", 98) + "\n")
	verdict := fmt.Sprintf("%sVerdict: PASS%s", cGreen+cBold, cReset)
	if failed {
		verdict = fmt.Sprintf("%sVerdict: FAIL (exit 2 — %s)%s", cRed+cBold, strings.Join(failReasons, ", "), cReset)
	}
	fmt.Fprintf(&b, "%s · %d modified · %d added · %d removed · %d DST hazards · %d collision groups\n",
		verdict,
		rep.Summary.Modified,
		rep.Summary.Added,
		rep.Summary.Removed,
		rep.Summary.DSTHazards,
		rep.Summary.CollisionGroups,
	)
	return b.String()
}

// SVG renders a self-contained terminal SVG card suitable for GitHub READMEs and PR artifacts.
func SVG(rep *diff.Report, commandLabel string, failed bool, failReasons []string) []byte {
	type svgLine struct {
		y     int
		draw  string
	}

	var rows []func(y int) string

	// Table header
	rows = append(rows, func(y int) string {
		return fmt.Sprintf(
			`  <text x="24" y="%d" class="mono hdr">CHANGE</text>`+"\n"+
				`  <text x="120" y="%d" class="mono hdr">JOB</text>`+"\n"+
				`  <text x="350" y="%d" class="mono hdr">SCHEDULE (TZ)</text>`+"\n"+
				`  <text x="640" y="%d" class="mono hdr">400-DAY IMPACT</text>`+"\n"+
				`  <line x1="24" y1="%d" x2="936" y2="%d" stroke="#30363d" stroke-width="1"/>`,
			y, y, y, y, y+9, y+9)
	})

	for _, ch := range rep.Changes {
		chCopy := ch
		fill := "#8b949e"
		switch chCopy.Kind {
		case diff.ChangeModified:
			fill = "#d29922"
		case diff.ChangeAdded:
			fill = "#3fb950"
		case diff.ChangeRemoved:
			fill = "#ff7b72"
		}
		sched := formatScheduleColumn(chCopy)
		rows = append(rows, func(y int) string {
			return fmt.Sprintf(
				`  <text x="24" y="%d" class="mono" fill="%s" font-weight="700">%s</text>`+"\n"+
					`  <text x="120" y="%d" class="mono fg">%s</text>`+"\n"+
					`  <text x="350" y="%d" class="mono dim">%s</text>`+"\n"+
					`  <text x="640" y="%d" class="mono fg">%s</text>`,
				y, fill, esc(string(chCopy.Kind)),
				y, esc(clip(chCopy.Name, 27)),
				y, esc(clip(sched, 34)),
				y, esc(clip(chCopy.ShiftSummary, 35)),
			)
		})
	}

	// Highlight top DST hazards & collisions succinctly
	maxHazards := len(rep.DSTHazards)
	if maxHazards > 2 {
		maxHazards = 2
	}
	for i := 0; i < maxHazards; i++ {
		h := rep.DSTHazards[i]
		kindLbl := "DST SKIP"
		detail := fmt.Sprintf("%s · %s %s skipped on spring-forward", clip(h.JobName, 24), h.LocalWall, h.TimeZone)
		if h.Kind == cronexpr.DSTRepeated {
			kindLbl = "DST 2X"
			detail = fmt.Sprintf("%s · %s %s repeats on fall-back", clip(h.JobName, 24), h.LocalWall, h.TimeZone)
		}
		rows = append(rows, func(y int) string {
			return fmt.Sprintf(
				`  <text x="24" y="%d" class="mono" fill="#ff7b72" font-weight="700">%s</text>`+"\n"+
					`  <text x="120" y="%d" class="mono dim">%s</text>`,
				y, esc(kindLbl), y, esc(clip(detail, 94)),
			)
		})
	}

	if len(rep.Collisions) > 0 {
		c := rep.Collisions[0]
		detail := fmt.Sprintf("%dx minute overlap (first %s): %s", c.Count, c.FirstUTC, strings.Join(c.Jobs, " + "))
		rows = append(rows, func(y int) string {
			return fmt.Sprintf(
				`  <text x="24" y="%d" class="mono" fill="#d29922" font-weight="700">COLLISION</text>`+"\n"+
					`  <text x="120" y="%d" class="mono dim">%s</text>`,
				y, y, esc(clip(detail, 94)),
			)
		})
	}

	if len(rep.ObserverDrifts) > 0 {
		d := rep.ObserverDrifts[0]
		detail := fmt.Sprintf("%s (`%s` UTC) shifts %s [%s] on %s",
			clip(d.JobName, 22), d.Cron, d.ObserverTZ, strings.Join(d.LocalClockSet, " <-> "), d.FirstShiftDate)
		rows = append(rows, func(y int) string {
			return fmt.Sprintf(
				`  <text x="24" y="%d" class="mono" fill="#58a6ff" font-weight="700">UTC DRIFT</text>`+"\n"+
					`  <text x="120" y="%d" class="mono dim">%s</text>`,
				y, y, esc(clip(detail, 94)),
			)
		})
	}

	startY := 98
	stepY := 25
	footerLineY := startY + len(rows)*stepY + 4
	footerTextY := footerLineY + 22
	totalHeight := footerTextY + 20

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="960" height="%d" viewBox="0 0 960 %d" role="img" aria-label="cronshift-diff schedule diff and DST terminal output">`+"\n", totalHeight, totalHeight)
	b.WriteString(`  <style>
    .mono { font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace; font-size: 13px; }
    .hdr  { fill: #8b949e; font-weight: 600; }
    .fg   { fill: #e6edf3; }
    .dim  { fill: #8b949e; }
  </style>
`)
	fmt.Fprintf(&b, `  <rect x="0" y="0" width="960" height="%d" rx="12" fill="#0d1117" stroke="#30363d" stroke-width="1.5"/>`+"\n", totalHeight)
	b.WriteString(`  <rect x="0" y="0" width="960" height="38" rx="12" fill="#161b22"/>
  <rect x="0" y="26" width="960" height="12" fill="#161b22"/>
  <circle cx="20" cy="19" r="6" fill="#ff5f56"/>
  <circle cx="40" cy="19" r="6" fill="#ffbd2e"/>
  <circle cx="60" cy="19" r="6" fill="#27c93f"/>
`)
	if commandLabel == "" {
		commandLabel = "cronshift-diff old/ new/ --days 400 --tz America/Chicago --strict"
	}
	fmt.Fprintf(&b, `  <text x="86" y="24" class="mono dim">$ %s</text>`+"\n", esc(commandLabel))
	fmt.Fprintf(&b, `  <text x="24" y="68" class="mono fg" font-weight="700">cronshift-diff v%s</text>`+"\n", esc(Version))
	fmt.Fprintf(&b, `  <text x="196" y="68" class="mono dim">— %d-day horizon (%s .. %s) · observer %s</text>`+"\n",
		rep.Summary.Days, esc(shortDate(rep.WindowStartUTC)), esc(shortDate(rep.WindowEndUTC)), esc(rep.ObserverTZ))

	y := startY
	for i, fn := range rows {
		b.WriteString(fn(y) + "\n")
		if i == 0 {
			y += 30
		} else {
			y += stepY
		}
	}

	verdictFill := "#3fb950"
	verdictText := "Verdict: PASS"
	if failed {
		verdictFill = "#ff7b72"
		verdictText = fmt.Sprintf("Verdict: FAIL (exit 2 — %s)", strings.Join(failReasons, ", "))
	}
	summaryTail := fmt.Sprintf(" · %d modified · %d added · %d DST · %d collision(s)",
		rep.Summary.Modified, rep.Summary.Added, rep.Summary.DSTHazards, rep.Summary.CollisionGroups)

	fmt.Fprintf(&b, `  <line x1="24" y1="%d" x2="936" y2="%d" stroke="#30363d" stroke-width="1"/>`+"\n", footerLineY, footerLineY)
	fmt.Fprintf(&b, `  <text x="24" y="%d" class="mono"><tspan fill="%s" font-weight="700">%s</tspan><tspan class="dim">%s</tspan></text>`+"\n",
		footerTextY, verdictFill, esc(verdictText), esc(summaryTail))
	b.WriteString("</svg>\n")
	return []byte(b.String())
}

func formatScheduleColumn(ch diff.ScheduleChange) string {
	switch ch.Kind {
	case diff.ChangeAdded:
		return fmt.Sprintf("%s (%s)", ch.NewCron, ch.NewTimeZone)
	case diff.ChangeRemoved:
		return fmt.Sprintf("%s (%s)", ch.OldCron, ch.OldTimeZone)
	case diff.ChangeModified:
		if ch.OldTimeZone == ch.NewTimeZone {
			return fmt.Sprintf("%s -> %s (%s)", ch.OldCron, ch.NewCron, ch.NewTimeZone)
		}
		return fmt.Sprintf("%s(%s)->%s(%s)", ch.OldCron, ch.OldTimeZone, ch.NewCron, ch.NewTimeZone)
	default:
		return fmt.Sprintf("%s (%s)", ch.NewCron, ch.NewTimeZone)
	}
}

func shortDate(rfc string) string {
	if len(rfc) >= 10 {
		return rfc[:10]
	}
	return rfc
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 3 {
		return s[:n]
	}
	return s[:n-3] + "..."
}

func esc(s string) string {
	return html.EscapeString(s)
}
