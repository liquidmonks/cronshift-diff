# Security Policy

## Supported Versions

| Version | Supported |
| :--- | :--- |
| `0.1.x` | Yes |

## Security Design

`cronshift-diff` is a **100% offline, zero-dependency, read-only Go CLI** built exclusively on the Go 1.22+ standard library (`go.mod` contains zero third-party `require` directives):

- It never opens network sockets, phones home, or collects telemetry.
- It parses local workflow YAML, Kubernetes `CronJob` YAML, and `crontab` files directly without executing shell commands embedded in cron entries.
- When `--git-ref` is passed, it invokes `git rev-parse`, `git ls-tree`, and `git show` with explicit argument vectors (never shell interpolation) and writes temporary blobs only to an isolated `os.MkdirTemp` directory that is removed immediately after parsing.

## Reporting a Vulnerability

Please report suspected security issues via [GitHub Security Advisories](https://github.com/liquidmonks/cronshift-diff/security/advisories/new) rather than opening a public issue. We acknowledge reports within 48 hours.
