# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.0.0] - 2026-08-17

Initial public release.

### Added

- Single, zero-dependency Go binary (`modernc.org/sqlite`, no cgo).
- Three operational modes sharing one SQLite database:
  - `serve` — loopback HTTP API with Basic auth (`opencode:<password>`) and
    CORS for the `oc://renderer` desktop origin.
  - `mcp` — Model Context Protocol server (protocol `2024-11-05`) over stdio
    with 8 memory tools.
  - CLI — `add`, `get`, `list`, `search`, `recall`, `rm`, `stats`, `prune`,
    `kv`, `export`, `import`, `version`.
- SQLite storage with WAL journal mode, FTS5 full-text search, and a ranked
  recall algorithm (BM25 + importance + recency + forgetting curve).
- Generic key/value store and SHA256 content-addressed blob table.
- NDJSON export/import for backup and migration.
- Auto-generated HTTP password persisted in the KV store (`auth.password`).

[1.0.0]: https://github.com/scartheseller72-max/opencode-memory/releases/tag/v1.0.0