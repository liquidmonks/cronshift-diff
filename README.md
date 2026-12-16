# cronshift-diff

[![CI](https://github.com/liquidmonks/cronshift-diff/actions/workflows/ci.yml/badge.svg)](https://github.com/liquidmonks/cronshift-diff/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/liquidmonks/cronshift-diff)](https://github.com/liquidmonks/cronshift-diff/releases)
[![Go 1.22+](https://img.shields.io/badge/go-1.22%2B-00ADD8)](https://github.com/liquidmonks/cronshift-diff/blob/main/go.mod)
[![Zero Dependencies](https://img.shields.io/badge/dependencies-0-2ea043)](https://github.com/liquidmonks/cronshift-diff/blob/main/go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](https://github.com/liquidmonks/cronshift-diff/blob/main/LICENSE)

> **“What actually changes across the next 400 days—including March & November Daylight Saving Time transitions—when we edit this cron schedule?”**

`cronshift-diff` is a zero-dependency Go CLI and GitHub Action that compares two versions of **GitHub Actions** workflows (`.github/workflows/*.yml`), **Kubernetes `CronJob`** manifests, or **`crontab`** files across a 400-day simulation horizon—surfacing exact shifted timestamps, Spring-Forward skipped runs, Fall-Back double/ambiguous runs, UTC-to-local wall-clock drift, and cross-job minute collisions before you merge.

<p align="center">
  <img src="assets/demo.svg" alt="cronshift-diff --demo terminal output" width="900">
</p>

---

## Why `cronshift-diff` Exists

Raw text diffs on cron strings (`- '10 4 * * *'` → `+ '30 2 * * *'`) hide four recurring operational traps:

1. **Spring-Forward Skipped Runs**: Moving a Kubernetes `CronJob` (`spec.timeZone: America/Chicago`) or `CRON_TZ` crontab job into `02:00–02:59` causes it to **silently skip** on the second Sunday of March.
2. **Fall-Back Ambiguous Windows**: Jobs scheduled between `01:00–01:59` in DST-observing zones hit an ambiguous repeated wall-clock hour every November.
3. **GitHub Actions UTC Wall-Clock Drift**: GitHub Actions evaluates `on.schedule` strictly in `UTC`, so a job written for `09:00 CDT` silently shifts an hour earlier (`08:00 CST`) every winter.
4. **Thundering-Herd Minute Collisions**: Nudging two backup or release workflows onto `0 4 * * *` triggers `400` exact-minute overlaps per year and lands inside GitHub Actions' `:00` top-of-hour queue congestion peak.

`cronshift-diff` simulates the real calendar with Go's embedded IANA `time/tzdata`—requiring **zero external dependencies**, **zero cluster credentials**, and **zero network access**.

---

## Quick Start (`Zero Setup Demo`)

Run the built-in demonstration immediately with `go run`:

```bash
go run github.com/liquidmonks/cronshift-diff@v0.1.0 --demo
```

Or install the standalone binary:

```bash
go install github.com/liquidmonks/cronshift-diff@v0.1.0
```

Prebuilt static binaries (`linux/amd64`, `linux/arm64`, `darwin/amd64`, `darwin/arm64`, `windows/amd64`) with `SHA256SUMS` are attached to every [GitHub Release](https://github.com/liquidmonks/cronshift-diff/releases).

---

## Real-World Usage

### 1. Diff Local Working Tree Workflows Against `origin/main`

```bash
cronshift-diff --git-ref origin/main .github/workflows \
  --tz America/Chicago \
  --fail-on new-dst-hazard,new-collision
```

### 2. Diff Two Kubernetes `CronJob` Manifests Across 400 Days

```bash
cronshift-diff k8s/cronjobs-before.yaml k8s/cronjobs-after.yaml \
  --days 400 \
  --strict
```

### 3. Diff Two `crontab` Files & Export Machine-Readable JSON + SVG Card

```bash
cronshift-diff /etc/crontab.bak /etc/crontab \
  --collision-window 5m \
  --json \
  --svg artifacts/cron-diff.svg
```

---

## GitHub Action (`Pull Request Schedule Guard`)

```yaml
- name: Audit cron schedule changes across 400 days & DST
  uses: liquidmonks/cronshift-diff@v0.1.0
  with:
    base-ref: origin/${{ github.base_ref }}
    path: .github/workflows
    timezone: America/Chicago
    fail-on: new-dst-hazard,new-collision
```

---

## Exit Codes & Policy Tripwires

| Exit Code | Meaning |
| :--- | :--- |
| `0` | Diff completed cleanly with no configured `--fail-on` tripwires triggered. |
| `1` | Invalid CLI flag, unreadable path, malformed cron field, or unknown IANA timezone. |
| `2` | One or more `--fail-on` policy tripwires triggered (`dst-hazard`, `new-dst-hazard`, `collision`, `new-collision`, `shift`, `removed`). |

---

## CLI Reference

```text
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
```

---

## License

MIT © [Liquid Monks](https://liquidmonks.com)
