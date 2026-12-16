# Contributing to `cronshift-diff`

Thanks for your interest in improving `cronshift-diff`!

## Development Setup

`cronshift-diff` uses **only the Go 1.22+ standard library** (`0` third-party dependencies).

```bash
git clone https://github.com/liquidmonks/cronshift-diff.git
cd cronshift-diff
go vet ./...
go test -race -v ./...
go run . --demo
```

## Pull Request Guidelines

1. **Open an issue first** for non-trivial changes or new schedule manifest adapters so we can align on scope.
2. **Keep dependencies at zero**: CI enforces `! grep -E '^[[:space:]]*require' go.mod` on every pull request.
3. **Include unit tests**: every parser edge case, DST rule, or diff enhancement must include tests passing `go test -race ./...`.
4. **Human review & AI transparency**: if AI tools assisted with drafting code or tests, please review every line yourself, verify tests locally, and note any AI assistance in the PR description.
