// cronshift-diff compares two versions of GitHub Actions workflows, Kubernetes
// CronJob manifests, or crontab files across 400 days—surfacing shifted firing
// times, Daylight Saving Time skips/repeats, UTC-to-local wall-clock drift, and
// cross-job minute collisions with zero external dependencies.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/liquidmonks/cronshift-diff/internal/diff"
	"github.com/liquidmonks/cronshift-diff/internal/manifest"
	"github.com/liquidmonks/cronshift-diff/internal/render"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

type cliConfig struct {
	days            int
	fromStr         string
	observerTZ      string
	formatStr       string
	collisionWinStr string
	gitRef          string
	failOn          string
	strict          bool
	asJSON          bool
	svgPath         string
	demo            bool
	showVersion     bool
	noColor         bool
	positional      []string
}

func run(args []string, stdout, stderr io.Writer) int {
	cfg, err := parseFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "cronshift-diff: %v\n", err)
		return 1
	}

	if cfg.showVersion {
		fmt.Fprintf(stdout, "cronshift-diff %s\n", render.Version)
		return 0
	}

	format, err := manifest.ParseFormat(cfg.formatStr)
	if err != nil {
		fmt.Fprintf(stderr, "cronshift-diff: %v\n", err)
		return 1
	}

	var collisionWindow time.Duration
	if strings.TrimSpace(cfg.collisionWinStr) != "" && cfg.collisionWinStr != "0" {
		collisionWindow, err = time.ParseDuration(cfg.collisionWinStr)
		if err != nil {
			fmt.Fprintf(stderr, "cronshift-diff: invalid --collision-window %q: %v\n", cfg.collisionWinStr, err)
			return 1
		}
	}

	var startUTC time.Time
	if strings.TrimSpace(cfg.fromStr) != "" {
		startUTC, err = parseStartTimestamp(cfg.fromStr)
		if err != nil {
			fmt.Fprintf(stderr, "cronshift-diff: invalid --from %q: %v\n", cfg.fromStr, err)
			return 1
		}
	}

	failGates, err := parseFailGates(cfg.failOn, cfg.strict)
	if err != nil {
		fmt.Fprintf(stderr, "cronshift-diff: %v\n", err)
		return 1
	}

	var oldEntries, newEntries []manifest.Entry
	cmdLabel := ""

	switch {
	case cfg.demo:
		oldEntries, newEntries = syntheticDemoEntries()
		if startUTC.IsZero() {
			startUTC = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
		}
		if cfg.observerTZ == "" {
			cfg.observerTZ = "America/Chicago"
		}
		if cfg.failOn == "" && !cfg.strict {
			// In --demo mode, default to strict gate evaluation so the receipt demonstrates exit tripwires clearly.
			failGates, _ = parseFailGates("", true)
		}
		cmdLabel = "cronshift-diff --demo"
	case cfg.gitRef != "":
		if len(cfg.positional) != 1 {
			fmt.Fprintln(stderr, "cronshift-diff: --git-ref requires exactly 1 target path (e.g. cronshift-diff --git-ref origin/main .github/workflows)")
			return 1
		}
		target := cfg.positional[0]
		oldEntries, err = loadFromGitRef(cfg.gitRef, target, format)
		if err != nil {
			fmt.Fprintf(stderr, "cronshift-diff: git-ref %s: %v\n", cfg.gitRef, err)
			return 1
		}
		newEntries, err = manifest.LoadPath(target, format)
		if err != nil {
			fmt.Fprintf(stderr, "cronshift-diff: %v\n", err)
			return 1
		}
		cmdLabel = fmt.Sprintf("cronshift-diff --git-ref %s %s", cfg.gitRef, target)
	default:
		if len(cfg.positional) != 2 {
			printUsage(stderr)
			return 1
		}
		oldEntries, err = manifest.LoadPath(cfg.positional[0], format)
		if err != nil {
			fmt.Fprintf(stderr, "cronshift-diff: old path: %v\n", err)
			return 1
		}
		newEntries, err = manifest.LoadPath(cfg.positional[1], format)
		if err != nil {
			fmt.Fprintf(stderr, "cronshift-diff: new path: %v\n", err)
			return 1
		}
		cmdLabel = fmt.Sprintf("cronshift-diff %s %s", filepath.Base(cfg.positional[0]), filepath.Base(cfg.positional[1]))
	}

	if cfg.observerTZ == "" {
		cfg.observerTZ = "UTC"
	}

	rep, err := diff.Compare(oldEntries, newEntries, diff.Options{
		StartUTC:        startUTC,
		Days:            cfg.days,
		ObserverTZ:      cfg.observerTZ,
		CollisionWindow: collisionWindow,
	})
	if err != nil {
		fmt.Fprintf(stderr, "cronshift-diff: %v\n", err)
		return 1
	}

	failed, reasons := evaluateGates(rep, failGates)

	if cfg.svgPath != "" {
		if dir := filepath.Dir(cfg.svgPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				fmt.Fprintf(stderr, "cronshift-diff: create svg directory: %v\n", err)
				return 1
			}
		}
		svgBytes := render.SVG(rep, cmdLabel, failed, reasons)
		if err := os.WriteFile(cfg.svgPath, svgBytes, 0o644); err != nil {
			fmt.Fprintf(stderr, "cronshift-diff: write svg: %v\n", err)
			return 1
		}
	}

	if cfg.asJSON {
		out, err := render.JSON(rep)
		if err != nil {
			fmt.Fprintf(stderr, "cronshift-diff: encode json: %v\n", err)
			return 1
		}
		_, _ = stdout.Write(out)
	} else {
		useColor := !cfg.noColor && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
		_, _ = io.WriteString(stdout, render.Terminal(rep, useColor, failed, reasons))
	}

	if failed {
		return 2
	}
	return 0
}

// parseFlags allows flags and positional arguments to be interleaved in any order
// (e.g. `cronshift-diff old.yml new.yml --days 400 --tz America/Chicago`).
func parseFlags(args []string, stderr io.Writer) (cliConfig, error) {
	var cfg cliConfig
	fs := flag.NewFlagSet("cronshift-diff", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	fs.IntVar(&cfg.days, "days", 400, "Simulation horizon in days")
	fs.StringVar(&cfg.fromStr, "from", "", "Anchor UTC timestamp (RFC3339 or YYYY-MM-DD)")
	fs.StringVar(&cfg.observerTZ, "tz", "", "Observer IANA timezone for UTC-to-local wall-clock drift (default: UTC)")
	fs.StringVar(&cfg.formatStr, "format", "auto", "Input format: auto, github, k8s, or crontab")
	fs.StringVar(&cfg.collisionWinStr, "collision-window", "0m", "Collision proximity window (e.g. 0m, 5m)")
	fs.StringVar(&cfg.gitRef, "git-ref", "", "Compare working tree path against a git ref (e.g. origin/main)")
	fs.StringVar(&cfg.failOn, "fail-on", "", "Comma-separated exit-2 tripwires: dst-hazard,collision,new-dst-hazard,new-collision,shift,removed")
	fs.BoolVar(&cfg.strict, "strict", false, "Shorthand for --fail-on dst-hazard,collision")
	fs.BoolVar(&cfg.asJSON, "json", false, "Emit structured JSON report")
	fs.StringVar(&cfg.svgPath, "svg", "", "Write standalone dark-mode terminal SVG card to path")
	fs.BoolVar(&cfg.demo, "demo", false, "Run self-contained demonstration")
	fs.BoolVar(&cfg.showVersion, "version", false, "Print version and exit")
	fs.BoolVar(&cfg.noColor, "no-color", false, "Disable ANSI terminal colors")

	boolFlags := map[string]bool{
		"--strict": true, "-strict": true,
		"--json": true, "-json": true,
		"--demo": true, "-demo": true,
		"--version": true, "-version": true,
		"--no-color": true, "-no-color": true,
		"--help": true, "-help": true, "-h": true,
	}

	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posArgs = append(posArgs, args[i+1:]...)
			break
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			if a == "-h" || a == "--help" || a == "-help" {
				printUsage(stderr)
				return cfg, flag.ErrHelp
			}
			flagArgs = append(flagArgs, a)
			if !strings.Contains(a, "=") && !boolFlags[a] && i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		} else {
			posArgs = append(posArgs, a)
		}
	}

	if err := fs.Parse(flagArgs); err != nil {
		return cfg, err
	}
	cfg.positional = append(cfg.positional, fs.Args()...)
	cfg.positional = append(cfg.positional, posArgs...)
	return cfg, nil
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `cronshift-diff v%s — Diff cron schedules across 400 days & Daylight Saving Time

Usage:
  cronshift-diff <old-file-or-dir> <new-file-or-dir> [options]
  cronshift-diff --git-ref <base-ref> <file-or-dir> [options]
  cronshift-diff --demo [--json] [--svg assets/demo.svg]

Options:
  --days N                 Simulation horizon in days (default: 400)
  --from TIMESTAMP         Anchor start timestamp in RFC3339 or YYYY-MM-DD (default: next UTC minute)
  --tz IANA_TZ             Observer timezone for UTC-to-local wall-clock drift (e.g. America/Chicago)
  --format FORMAT          Manifest format: auto, github, k8s, or crontab (default: auto)
  --collision-window DUR   Cross-job overlap window, e.g. 0m or 5m (default: 0m)
  --git-ref REF            Compare live path against git revision (e.g. origin/main)
  --fail-on LIST           Exit 2 on: dst-hazard,new-dst-hazard,collision,new-collision,shift,removed
  --strict                 Shorthand for --fail-on dst-hazard,collision
  --json                   Emit machine-readable JSON report
  --svg FILE               Write dark-mode terminal SVG receipt card
  --no-color               Disable ANSI colors
  --demo                   Run self-contained demonstration
  --version                Print version
`, render.Version)
}

func parseStartTimestamp(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("expected RFC3339 (2026-12-20T00:00:00Z) or YYYY-MM-DD")
}

func parseFailGates(raw string, strict bool) (map[string]bool, error) {
	gates := make(map[string]bool)
	if strict {
		gates["dst-hazard"] = true
		gates["collision"] = true
	}
	if strings.TrimSpace(raw) == "" {
		return gates, nil
	}
	valid := map[string]bool{
		"dst-hazard":     true,
		"new-dst-hazard": true,
		"collision":      true,
		"new-collision":  true,
		"shift":          true,
		"removed":        true,
	}
	for _, tok := range strings.Split(raw, ",") {
		k := strings.ToLower(strings.TrimSpace(tok))
		if k == "" || k == "none" {
			continue
		}
		if !valid[k] {
			return nil, fmt.Errorf("unknown --fail-on gate %q (valid: dst-hazard,new-dst-hazard,collision,new-collision,shift,removed)", tok)
		}
		gates[k] = true
	}
	return gates, nil
}

func evaluateGates(rep *diff.Report, gates map[string]bool) (bool, []string) {
	var reasons []string
	if gates["dst-hazard"] && rep.Summary.DSTHazards > 0 {
		reasons = append(reasons, fmt.Sprintf("%d DST hazard(s)", rep.Summary.DSTHazards))
	} else if gates["new-dst-hazard"] && rep.Summary.IntroducedDSTHazards > 0 {
		reasons = append(reasons, fmt.Sprintf("%d introduced DST hazard(s)", rep.Summary.IntroducedDSTHazards))
	}
	if gates["collision"] && rep.Summary.CollisionGroups > 0 {
		reasons = append(reasons, fmt.Sprintf("%d collision group(s)", rep.Summary.CollisionGroups))
	} else if gates["new-collision"] && rep.Summary.IntroducedCollisions > 0 {
		reasons = append(reasons, fmt.Sprintf("%d introduced collision group(s)", rep.Summary.IntroducedCollisions))
	}
	if gates["shift"] && rep.Summary.Modified > 0 {
		reasons = append(reasons, fmt.Sprintf("%d modified schedule(s)", rep.Summary.Modified))
	}
	if gates["removed"] && rep.Summary.Removed > 0 {
		reasons = append(reasons, fmt.Sprintf("%d removed schedule(s)", rep.Summary.Removed))
	}
	return len(reasons) > 0, reasons
}

func loadFromGitRef(ref, target string, format manifest.Format) ([]manifest.Entry, error) {
	rootBytes, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil, fmt.Errorf("not inside a git repository: %w", err)
	}
	repoRoot := strings.TrimSpace(string(rootBytes))
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return nil, err
	}
	relTarget, err := filepath.Rel(repoRoot, absTarget)
	if err != nil {
		return nil, err
	}
	relTarget = filepath.ToSlash(relTarget)

	// List files existing under relTarget in git ref (returns empty slice cleanly if path is newly added).
	lsCmd := exec.Command("git", "-C", repoRoot, "ls-tree", "-r", "--name-only", ref, "--", relTarget)
	lsOut, err := lsCmd.Output()
	if err != nil {
		return nil, fmt.Errorf("unable to inspect ref %q: %w", ref, err)
	}
	files := strings.Fields(strings.TrimSpace(string(lsOut)))
	if len(files) == 0 {
		return nil, nil
	}

	tmpDir, err := os.MkdirTemp("", "cronshift-gitref-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	singleFile := len(files) == 1 && files[0] == relTarget
	for _, f := range files {
		showCmd := exec.Command("git", "-C", repoRoot, "show", fmt.Sprintf("%s:%s", ref, f))
		content, err := showCmd.Output()
		if err != nil {
			continue
		}
		var dest string
		if singleFile {
			dest = filepath.Join(tmpDir, filepath.Base(f))
		} else {
			sub, err := filepath.Rel(relTarget, f)
			if err != nil {
				sub = filepath.Base(f)
			}
			dest = filepath.Join(tmpDir, sub)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dest, content, 0o644); err != nil {
			return nil, err
		}
	}

	if singleFile {
		return manifest.LoadPath(filepath.Join(tmpDir, filepath.Base(relTarget)), format)
	}
	return manifest.LoadPath(tmpDir, format)
}

func syntheticDemoEntries() ([]manifest.Entry, []manifest.Entry) {
	oldEntries := []manifest.Entry{
		{
			Key:      "github:nightly-backup#1",
			Source:   "nightly-backup.yml",
			Format:   manifest.FormatGitHub,
			Name:     "Nightly Restic Backup",
			Cron:     "15 3 * * *",
			TimeZone: "UTC",
		},
		{
			Key:      "github:release-audit#1",
			Source:   "release-audit.yml",
			Format:   manifest.FormatGitHub,
			Name:     "Release Checksum Audit",
			Cron:     "0 4 * * *",
			TimeZone: "UTC",
		},
		{
			Key:      "k8s:finance/billing-rollup",
			Source:   "cronjobs.yaml",
			Format:   manifest.FormatK8s,
			Name:     "finance/billing-rollup",
			Cron:     "10 4 * * *",
			TimeZone: "America/Chicago",
		},
	}

	newEntries := []manifest.Entry{
		{
			Key:      "github:nightly-backup#1",
			Source:   "nightly-backup.yml",
			Format:   manifest.FormatGitHub,
			Name:     "Nightly Restic Backup",
			Cron:     "0 4 * * *", // Shifted +45m into exact :00 collision with Release Checksum Audit!
			TimeZone: "UTC",
		},
		{
			Key:      "github:release-audit#1",
			Source:   "release-audit.yml",
			Format:   manifest.FormatGitHub,
			Name:     "Release Checksum Audit",
			Cron:     "0 4 * * *",
			TimeZone: "UTC",
		},
		{
			Key:      "k8s:finance/billing-rollup",
			Source:   "cronjobs.yaml",
			Format:   manifest.FormatK8s,
			Name:     "finance/billing-rollup",
			Cron:     "30 2 * * *", // Moved into 02:30 America/Chicago Spring-Forward skip gap!
			TimeZone: "America/Chicago",
		},
		{
			Key:      "crontab:/usr/local/bin/prune-wal",
			Source:   "crontab",
			Format:   manifest.FormatCrontab,
			Name:     "/usr/local/bin/prune-wal",
			Cron:     "30 1 * * SUN", // Repeats twice on Fall-Back Sunday in America/Chicago!
			TimeZone: "America/Chicago",
		},
	}
	return oldEntries, newEntries
}
