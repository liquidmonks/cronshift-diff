// Package manifest extracts scheduled cron jobs from GitHub Actions workflows,
// Kubernetes CronJob manifests, and standard crontab files using only the Go stdlib.
package manifest

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Format identifies the schedule manifest source format.
type Format string

const (
	FormatAuto    Format = "auto"
	FormatGitHub  Format = "github"
	FormatK8s     Format = "k8s"
	FormatCrontab Format = "crontab"
)

// Entry represents a single scheduled cron job discovered in a manifest.
type Entry struct {
	Key       string `json:"key"`
	Source    string `json:"source"`
	Format    Format `json:"format"`
	Name      string `json:"name"`
	Cron      string `json:"cron"`
	TimeZone  string `json:"timezone"`
	Suspended bool   `json:"suspended,omitempty"`
	Line      int    `json:"line,omitempty"`
}

// ParseFormat validates a user-supplied format string.
func ParseFormat(raw string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "auto":
		return FormatAuto, nil
	case "github", "gha", "github-actions":
		return FormatGitHub, nil
	case "k8s", "kubernetes", "cronjob":
		return FormatK8s, nil
	case "crontab", "cron":
		return FormatCrontab, nil
	default:
		return "", fmt.Errorf("unsupported format %q (expected auto, github, k8s, or crontab)", raw)
	}
}

// LoadPath loads schedule entries from a single file or recursively from a directory.
func LoadPath(target string, format Format) ([]Entry, error) {
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		data, err := os.ReadFile(target)
		if err != nil {
			return nil, err
		}
		return ParseBytes(filepath.Base(target), data, format)
	}

	var all []Entry
	err = filepath.WalkDir(target, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !isCandidateScheduleFile(d.Name(), format) {
			return nil
		}
		rel, err := filepath.Rel(target, p)
		if err != nil {
			rel = filepath.Base(p)
		}
		rel = filepath.ToSlash(rel)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		entries, err := ParseBytes(rel, data, format)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		all = append(all, entries...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Key != all[j].Key {
			return all[i].Key < all[j].Key
		}
		return all[i].Cron < all[j].Cron
	})
	return all, nil
}

func isCandidateScheduleFile(name string, format Format) bool {
	lower := strings.ToLower(name)
	if format == FormatCrontab {
		return true
	}
	if strings.HasSuffix(lower, ".yml") || strings.HasSuffix(lower, ".yaml") ||
		strings.HasSuffix(lower, ".cron") || strings.HasSuffix(lower, ".crontab") ||
		strings.HasPrefix(lower, "crontab") {
		return true
	}
	return false
}

// ParseBytes extracts cron schedules from raw file contents.
func ParseBytes(source string, data []byte, format Format) ([]Entry, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	actual := format
	if actual == FormatAuto {
		actual = detectFormat(source, text)
	}
	switch actual {
	case FormatK8s:
		return parseK8sCronJobs(source, text), nil
	case FormatGitHub:
		return parseGitHubWorkflow(source, text), nil
	case FormatCrontab:
		return parseCrontab(source, text), nil
	default:
		return nil, fmt.Errorf("unable to determine format for %s", source)
	}
}

func detectFormat(source, text string) Format {
	lowerName := strings.ToLower(filepath.Base(source))
	if strings.HasPrefix(lowerName, "crontab") || strings.HasSuffix(lowerName, ".cron") || strings.HasSuffix(lowerName, ".crontab") {
		return FormatCrontab
	}
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(stripYAMLComment(rawLine))
		if line == "" {
			continue
		}
		k, v, ok := splitYAMLKeyVal(line)
		if ok && k == "kind" && unquote(v) == "CronJob" {
			return FormatK8s
		}
	}
	if strings.HasSuffix(lowerName, ".yml") || strings.HasSuffix(lowerName, ".yaml") {
		return FormatGitHub
	}
	// Inspect non-comment lines to distinguish YAML from crontab.
	for _, rawLine := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "@") || strings.HasPrefix(trimmed, "CRON_TZ=") || strings.HasPrefix(trimmed, "TZ=") {
			return FormatCrontab
		}
		if _, _, ok := splitYAMLKeyVal(trimmed); ok {
			return FormatGitHub
		}
		return FormatCrontab
	}
	return FormatGitHub
}

func parseGitHubWorkflow(source, text string) []Entry {
	lines := strings.Split(text, "\n")
	workflowName := strings.TrimSuffix(filepath.Base(source), filepath.Ext(source))

	inOn := false
	onIndent := -1
	inSchedule := false
	scheduleIndent := -1

	type rawCron struct {
		cron string
		line int
	}
	var crons []rawCron

	for idx, rawLine := range lines {
		cleaned := stripYAMLComment(rawLine)
		trimmed := strings.TrimSpace(cleaned)
		if trimmed == "" {
			continue
		}
		if trimmed == "---" {
			inOn = false
			inSchedule = false
			continue
		}
		indent := countIndent(cleaned)

		// Top-level workflow name
		if indent == 0 {
			if k, v, ok := splitYAMLKeyVal(trimmed); ok && unquote(k) == "name" && v != "" {
				workflowName = unquote(v)
			}
		}

		if inSchedule && indent <= scheduleIndent {
			inSchedule = false
		}
		if inOn && indent <= onIndent {
			inOn = false
			inSchedule = false
		}

		if !inOn {
			if k, v, ok := splitYAMLKeyVal(trimmed); ok && unquote(k) == "on" && indent == 0 {
				if v == "" {
					inOn = true
					onIndent = indent
				}
			}
			continue
		}

		if !inSchedule {
			if k, v, ok := splitYAMLKeyVal(trimmed); ok && unquote(k) == "schedule" {
				if v == "" {
					inSchedule = true
					scheduleIndent = indent
				}
				continue
			}
		}

		if inSchedule {
			item := trimmed
			if strings.HasPrefix(item, "-") {
				item = strings.TrimSpace(strings.TrimPrefix(item, "-"))
			}
			if k, v, ok := splitYAMLKeyVal(item); ok && unquote(k) == "cron" && v != "" {
				crons = append(crons, rawCron{cron: unquote(v), line: idx + 1})
			}
		}
	}

	entries := make([]Entry, 0, len(crons))
	baseStem := strings.TrimSuffix(source, filepath.Ext(source))
	for i, c := range crons {
		key := fmt.Sprintf("github:%s#%d", baseStem, i+1)
		displayName := workflowName
		if len(crons) > 1 {
			displayName = fmt.Sprintf("%s [#%d]", workflowName, i+1)
		}
		entries = append(entries, Entry{
			Key:      key,
			Source:   source,
			Format:   FormatGitHub,
			Name:     displayName,
			Cron:     c.cron,
			TimeZone: "UTC",
			Line:     c.line,
		})
	}
	return entries
}

func parseK8sCronJobs(source, text string) []Entry {
	docs := splitYAMLDocuments(text)
	var entries []Entry

	for _, doc := range docs {
		isCronJob := false
		name := ""
		namespace := "default"
		schedule := ""
		tz := "UTC"
		suspended := false
		schedLine := 0

		section := ""
		sectionIndent := -1

		for _, dl := range doc {
			cleaned := stripYAMLComment(dl.raw)
			trimmed := strings.TrimSpace(cleaned)
			if trimmed == "" {
				continue
			}
			indent := countIndent(cleaned)
			if section != "" && indent <= sectionIndent {
				section = ""
				sectionIndent = -1
			}

			k, v, ok := splitYAMLKeyVal(trimmed)
			if !ok {
				continue
			}
			key := unquote(k)
			val := unquote(v)

			if indent == 0 {
				switch key {
				case "kind":
					if val == "CronJob" {
						isCronJob = true
					}
				case "metadata", "spec":
					if v == "" {
						section = key
						sectionIndent = indent
					}
				}
				continue
			}

			if section == "metadata" {
				// Only capture direct metadata children (not nested labels/annotations)
				if indent <= sectionIndent+4 {
					switch key {
					case "name":
						if name == "" && val != "" {
							name = val
						}
					case "namespace":
						if val != "" {
							namespace = val
						}
					}
				}
			} else if section == "spec" {
				// Only capture CronJobSpec top-level keys (jobTemplate sits deeper)
				if indent <= sectionIndent+4 {
					switch key {
					case "schedule":
						if schedule == "" && val != "" {
							schedule = val
							schedLine = dl.lineNum
						}
					case "timeZone":
						if val != "" {
							tz = val
						}
					case "suspend":
						suspended = strings.EqualFold(val, "true")
					case "jobTemplate":
						// Enter a sub-block so inner Pod specs never shadow CronJobSpec keys.
						section = "jobTemplate"
						sectionIndent = indent
					}
				}
			}
		}

		if isCronJob && schedule != "" {
			if name == "" {
				name = "unnamed-cronjob"
			}
			fullName := fmt.Sprintf("%s/%s", namespace, name)
			entries = append(entries, Entry{
				Key:       "k8s:" + fullName,
				Source:    source,
				Format:    FormatK8s,
				Name:      fullName,
				Cron:      schedule,
				TimeZone:  tz,
				Suspended: suspended,
				Line:      schedLine,
			})
		}
	}

	return entries
}

type docLine struct {
	raw     string
	lineNum int
}

func splitYAMLDocuments(text string) [][]docLine {
	rawLines := strings.Split(text, "\n")
	var docs [][]docLine
	var cur []docLine
	for i, l := range rawLines {
		t := strings.TrimSpace(stripYAMLComment(l))
		if t == "---" || t == "..." {
			if len(cur) > 0 {
				docs = append(docs, cur)
				cur = nil
			}
			continue
		}
		cur = append(cur, docLine{raw: l, lineNum: i + 1})
	}
	if len(cur) > 0 {
		docs = append(docs, cur)
	}
	return docs
}

func parseCrontab(source, text string) []Entry {
	lines := strings.Split(text, "\n")
	currentTZ := "UTC"
	var entries []Entry
	cmdCounts := make(map[string]int)

	for idx, rawLine := range lines {
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Environment variable assignment (e.g. CRON_TZ=America/Chicago, SHELL=/bin/sh)
		if eq := strings.IndexByte(trimmed, '='); eq > 0 && !strings.ContainsAny(trimmed[:eq], " \t") {
			envKey := strings.TrimSpace(trimmed[:eq])
			envVal := unquote(strings.TrimSpace(trimmed[eq+1:]))
			if envKey == "CRON_TZ" || envKey == "TZ" {
				if envVal != "" {
					currentTZ = envVal
				}
			}
			continue
		}

		var cronPart, cmdPart string
		fields := strings.Fields(trimmed)
		if strings.HasPrefix(trimmed, "@") {
			if len(fields) < 2 {
				continue
			}
			cronPart = fields[0]
			cmdPart = strings.TrimSpace(trimmed[len(fields[0]):])
		} else {
			if len(fields) < 6 {
				continue
			}
			cronPart = strings.Join(fields[:5], " ")
			// Slice command cleanly after the 5th whitespace-delimited field.
			rest := trimmed
			for i := 0; i < 5; i++ {
				rest = strings.TrimLeft(rest, " \t")
				sp := strings.IndexAny(rest, " \t")
				if sp == -1 {
					rest = ""
					break
				}
				rest = rest[sp:]
			}
			cmdPart = strings.TrimSpace(rest)
		}
		// Strip trailing unescaped crontab stdin '%' comment/input marker only for display cleanliness? Keep exact command before unescaped # if inline comment absent; in crontab '#' inside command is literal, so keep cmdPart intact.
		cmdCounts[cmdPart]++
		key := fmt.Sprintf("crontab:%s", cmdPart)
		if cmdCounts[cmdPart] > 1 {
			key = fmt.Sprintf("crontab:%s#%d", cmdPart, cmdCounts[cmdPart])
		}
		entries = append(entries, Entry{
			Key:      key,
			Source:   source,
			Format:   FormatCrontab,
			Name:     truncateLabel(cmdPart, 56),
			Cron:     cronPart,
			TimeZone: currentTZ,
			Line:     idx + 1,
		})
	}
	return entries
}

func truncateLabel(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen-1] + "…"
}

func countIndent(s string) int {
	n := 0
	for _, ch := range s {
		if ch == ' ' {
			n++
		} else if ch == '\t' {
			n += 2
		} else {
			break
		}
	}
	return n
}

func stripYAMLComment(s string) string {
	inSingle := false
	inDouble := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			if i == 0 || s[i-1] != '\\' {
				inDouble = !inDouble
			}
		} else if ch == '#' && !inSingle && !inDouble {
			if i == 0 || s[i-1] == ' ' || s[i-1] == '\t' {
				return strings.TrimRight(s[:i], " \t")
			}
		}
	}
	return strings.TrimRight(s, " \t")
}

func splitYAMLKeyVal(s string) (string, string, bool) {
	inSingle := false
	inDouble := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
		} else if ch == '"' && !inSingle {
			if i == 0 || s[i-1] != '\\' {
				inDouble = !inDouble
			}
		} else if ch == ':' && !inSingle && !inDouble {
			if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t' {
				return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:]), true
			}
		}
	}
	return "", "", false
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"') {
			return s[1 : len(s)-1]
		}
	}
	return s
}
