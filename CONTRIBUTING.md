# Contributing

Thanks for your interest in `opencode-memory`. This project is small and
focused — a single static binary giving the OpenCode agent persistent memory.

## Requirements

- Go 1.25 or newer
- Git
- (Optional) `gh` CLI for release tasks

## Getting started

```bash
git clone https://github.com/scartheseller72-max/opencode-memory.git
cd opencode-memory
go build -o opencode-memory.exe .
go test ./...
go vet ./...
```

## Development workflow

1. Fork the repository and create a feature branch.
2. Make your changes. Keep the module boundary clean:
   - `internal/store` — storage, schema, ranking. No HTTP or protocol code.
   - `internal/server` — HTTP layer. Talks to the store only.
   - `internal/mcp` — MCP layer. Talks to the store only.
   - `main.go` — CLI wiring only. No business logic.
3. Run `gofmt -l .` and `go vet ./...` — both must be clean.
4. Add or update tests where behavior changes (the store layer currently has
   no tests; a `store_test.go` covering CRUD, search, recall ranking, and
   export/import would be very welcome).
5. Update `README.md` and `docs/` if the user-facing surface changed
   (commands, endpoints, MCP tools).
6. Commit with a concise message, push, and open a pull request.

## Commit style

- Imperative mood, lowercase: `fix: cap list limit before offset`, `feat: add
  kv keys endpoint`.
- Keep each commit focused on one change.

## Testing

There is no external test framework — plain `go test` with the standard
library. Tests must not require network access; use a temp database path
(`t.TempDir()`) for store tests.

## Releases

Releases are tagged `vX.Y.Z` (SemVer) against the `main` branch. The Windows
binary is built with `GOOS=windows GOARCH=amd64 go build -o opencode-memory.exe .`
and attached to the GitHub release.

## Code of conduct

Be respectful and constructive. This is a hobby-scale project; maintainers
review pull requests as time permits.