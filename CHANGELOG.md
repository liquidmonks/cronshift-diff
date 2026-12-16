# Changelog

All notable changes to `cronshift-diff` will be documented in this file.

## [0.1.0] - 2026-12-19

### Added
- Zero-dependency Go 1.22+ 5-field POSIX/Vixie cron parser supporting lists, ranges, steps, named months/weekdays, and `@hourly`/`@daily`/`@weekly`/`@monthly`/`@yearly` macros.
- Exact 400-day timezone simulator powered by embedded `time/tzdata`, detecting Spring-Forward skipped local runs (`spring_forward_skip`) and Fall-Back repeated wall-clock windows (`fall_back_repeat`).
- Manifest parsers for GitHub Actions workflows (`.github/workflows/*.yml`), multi-document Kubernetes `CronJob` YAML (`spec.schedule`, `spec.timeZone`, `spec.suspend`), and stateful `CRON_TZ`/`TZ` `crontab` files.
- Cross-schedule minute-collision detector (`--collision-window`), UTC-to-observer wall-clock DST drift detector (`--tz`), and GitHub Actions `:00` top-of-hour runner queue hotspot advisories.
- `--git-ref` working-tree comparison mode, structured `--json` output, standalone dark-mode `--svg` receipt renderer, `--demo` showcase, and composite `action.yml` GitHub Action.
