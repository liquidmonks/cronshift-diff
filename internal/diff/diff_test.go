package diff

import (
	"testing"
	"time"

	"github.com/liquidmonks/cronshift-diff/internal/manifest"
)

func TestCompareDetectsShiftDSTCollisionAndObserverDrift(t *testing.T) {
	oldEntries := []manifest.Entry{
		{
			Key:      "github:backup#1",
			Source:   "backup.yml",
			Format:   manifest.FormatGitHub,
			Name:     "Nightly Backup",
			Cron:     "15 3 * * *",
			TimeZone: "UTC",
		},
		{
			Key:      "github:digest#1",
			Source:   "digest.yml",
			Format:   manifest.FormatGitHub,
			Name:     "Team Digest",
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
			Key:      "github:backup#1",
			Source:   "backup.yml",
			Format:   manifest.FormatGitHub,
			Name:     "Nightly Backup",
			Cron:     "0 4 * * *", // Shifted +45m into exact :00 collision with Team Digest!
			TimeZone: "UTC",
		},
		{
			Key:      "github:digest#1",
			Source:   "digest.yml",
			Format:   manifest.FormatGitHub,
			Name:     "Team Digest",
			Cron:     "0 4 * * *",
			TimeZone: "UTC",
		},
		{
			Key:      "k8s:finance/billing-rollup",
			Source:   "cronjobs.yaml",
			Format:   manifest.FormatK8s,
			Name:     "finance/billing-rollup",
			Cron:     "30 2 * * *", // Moved into 02:30 America/Chicago Spring-Forward DST gap!
			TimeZone: "America/Chicago",
		},
	}

	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	rep, err := Compare(oldEntries, newEntries, Options{
		StartUTC:   start,
		Days:       400,
		ObserverTZ: "America/Chicago",
	})
	if err != nil {
		t.Fatal(err)
	}

	if rep.Summary.Modified != 2 || rep.Summary.Unchanged != 1 {
		t.Fatalf("unexpected change counts: %+v", rep.Summary)
	}
	if rep.Summary.IntroducedCollisions != 1 || rep.Summary.TotalCollidingEvents != 400 {
		t.Fatalf("expected 1 introduced collision group with 400 events, got %+v", rep.Summary)
	}
	if rep.Summary.IntroducedDSTHazards < 1 {
		t.Fatalf("expected introduced DST hazard for 02:30 America/Chicago, got %+v", rep.DSTHazards)
	}
	if rep.Summary.ObserverDrifts != 2 {
		t.Fatalf("expected 2 UTC observer drifts in America/Chicago, got %d", rep.Summary.ObserverDrifts)
	}
	if rep.Summary.QueueAdvisories != 2 {
		t.Fatalf("expected 2 :00 top-of-hour queue advisories, got %d", rep.Summary.QueueAdvisories)
	}
}
