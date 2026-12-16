package manifest

import "testing"

func TestParseGitHubWorkflow(t *testing.T) {
	yml := `
name: Nightly Restic Backup
"on":
  workflow_dispatch:
  schedule:
    - cron: '15 3 * * *' # 03:15 UTC
    - cron: "0 14 * * 1-5"
jobs:
  backup:
    runs-on: ubuntu-latest
`
	entries, err := ParseBytes("nightly.yml", []byte(yml), FormatAuto)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d: %+v", len(entries), entries)
	}
	if entries[0].Cron != "15 3 * * *" || entries[0].TimeZone != "UTC" || entries[0].Format != FormatGitHub {
		t.Fatalf("unexpected entry[0]: %+v", entries[0])
	}
	if entries[1].Cron != "0 14 * * 1-5" {
		t.Fatalf("unexpected entry[1]: %+v", entries[1])
	}
}

func TestParseK8sMultiDocCronJobs(t *testing.T) {
	yml := `
apiVersion: batch/v1
kind: CronJob
metadata:
  name: billing-rollup
  namespace: finance
spec:
  schedule: "30 2 * * *"
  timeZone: "America/Chicago"
  jobTemplate:
    spec:
      template:
        metadata:
          name: inner-pod-should-not-override
---
apiVersion: batch/v1
kind: CronJob
metadata:
  name: stale-cleanup
spec:
  schedule: "@hourly"
  suspend: true
`
	entries, err := ParseBytes("cronjobs.yaml", []byte(yml), FormatAuto)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 CronJobs, got %d", len(entries))
	}
	if entries[0].Name != "finance/billing-rollup" || entries[0].TimeZone != "America/Chicago" || entries[0].Suspended {
		t.Fatalf("unexpected entry[0]: %+v", entries[0])
	}
	if entries[1].Name != "default/stale-cleanup" || !entries[1].Suspended || entries[1].Cron != "@hourly" {
		t.Fatalf("unexpected entry[1]: %+v", entries[1])
	}
}

func TestParseCrontabWithStatefulTZ(t *testing.T) {
	tab := `
# Production host crontab
SHELL=/bin/bash
CRON_TZ=America/New_York
0 2 * * * /usr/local/bin/pg-backup --full
@hourly /usr/local/bin/health-ping
CRON_TZ=UTC
15 */6 * * * /usr/local/bin/sync-s3
`
	entries, err := ParseBytes("crontab", []byte(tab), FormatAuto)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 3 {
		t.Fatalf("expected 3 crontab entries, got %d", len(entries))
	}
	if entries[0].TimeZone != "America/New_York" || entries[0].Cron != "0 2 * * *" {
		t.Fatalf("unexpected entry[0]: %+v", entries[0])
	}
	if entries[1].Cron != "@hourly" || entries[1].TimeZone != "America/New_York" {
		t.Fatalf("unexpected entry[1]: %+v", entries[1])
	}
	if entries[2].TimeZone != "UTC" || entries[2].Cron != "15 */6 * * *" {
		t.Fatalf("unexpected entry[2]: %+v", entries[2])
	}
}
