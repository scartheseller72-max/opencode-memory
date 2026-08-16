<p align="center">
  <h1 align="center">opencode-memory</h1>
  <p align="center">
    <strong>Persistent memory store for OpenCode Desktop</strong>
    <br />
    <em>One static binary. Three interfaces. Infinite context.</em>
  </p>
  <p align="center">
    <a href="#quick-start"><img src="https://img.shields.io/badge/Quick_Start-brightgreen?style=for-the-badge" alt="Quick Start" /></a>
    <a href="#http-api-reference"><img src="https://img.shields.io/badge/API_Docs-blue?style=for-the-badge" alt="API Docs" /></a>
    <a href="#mcp-integration"><img src="https://img.shields.io/badge/MCP-purple?style=for-the-badge" alt="MCP" /></a>
  </p>
  <p align="center">
    <img src="https://img.shields.io/badge/Go-1.25+-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.25+" />
    <img src="https://img.shields.io/badge/SQLite-WAL_+_FTS5-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite" />
    <img src="https://img.shields.io/badge/MCP-2024--11--05-8B5CF6?style=flat-square" alt="MCP Protocol" />
    <img src="https://img.shields.io/badge/License-MIT-yellow?style=flat-square" alt="MIT License" />
    <img src="https://img.shields.io/badge/Binary-Zero_Dependencies-success?style=flat-square" alt="Zero Dependencies" />
  </p>
</p>

---

## Table of Contents

- [Overview](#overview)
- [Architecture](#architecture)
- [Features](#features)
- [Installation](#installation)
  - [Build from Source](#build-from-source)
  - [Cross-Compilation](#cross-compilation)
- [Quick Start](#quick-start)
- [Configuration](#configuration)
  - [Database Location](#database-location)
  - [Environment Variables](#environment-variables)
- [CLI Reference](#cli-reference)
- [MCP Integration](#mcp-integration)
  - [OpenCode Desktop Setup](#opencode-desktop-setup)
  - [MCP Tools](#mcp-tools)
- [HTTP API Reference](#http-api-reference)
  - [Authentication](#authentication)
  - [Endpoints](#endpoints)
- [Memory Model](#memory-model)
  - [Schema](#schema)
  - [Recall Algorithm](#recall-algorithm)
  - [Memory Kinds](#memory-kinds)
- [Storage Internals](#storage-internals)
- [Design Decisions](#design-decisions)
- [Project Structure](#project-structure)
- [Documentation](#documentation)
- [Acknowledgments](#acknowledgments)
- [License](#license)

---

## Overview

**opencode-memory** gives the [OpenCode Desktop](https://github.com/anomalyco/opencode) agent a real, persistent memory that survives across sessions. It ships as a **single, zero-dependency binary** with three operational modes:

| Mode | Transport | Purpose |
|:-----|:----------|:--------|
| **`mcp`** | stdio (JSON-RPC 2.0) | Model Context Protocol server — the OpenCode agent gets `memory_store` / `memory_recall` tools and remembers things across sessions |
| **`serve`** | HTTP | REST API following the desktop sidecar conventions: loopback-only, Basic auth `opencode:<password>`, CORS for `oc://renderer` |
| **CLI** | terminal | Interactive commands: `add`, `get`, `list`, `search`, `recall`, `rm`, `stats`, `prune`, `kv`, `export`, `import` |

All three modes share the same underlying SQLite database with WAL journaling and FTS5 full-text search.

---

## Architecture

```
┌─────────────────────────────────────────────────────────────┐
│                    OpenCode Desktop App                     │
│                                                             │
│  ┌──────────────┐    ┌──────────────┐   ┌────────────────┐  │
│  │   Renderer   │    │   Sidecar    │   │  opencode.json │  │
│  │ oc://renderer│    │  HTTP + Auth │   │  (MCP entry)   │  │
│  └──────┬───────┘    └──────────────┘   └───────┬────────┘  │
│         │                                       │           │
└─────────┼───────────────────────────────────────┼───────────┘
          │ CORS                         stdio    │
          ▼                                       ▼
┌─────────────────────────────────────────────────────────────┐
│                    opencode-memory binary                   │
│                                                             │
│  ┌──────────────┐  ┌──────────────┐  ┌───────────────────┐ │
│  │  HTTP Server │  │  MCP Server  │  │   CLI Interface   │ │
│  │  (serve)     │  │  (stdio)     │  │   (add/recall/…)  │ │
│  └──────┬───────┘  └──────┬───────┘  └─────────┬─────────┘ │
│         │                 │                     │           │
│         └─────────────────┼─────────────────────┘           │
│                           ▼                                 │
│              ┌─────────────────────┐                        │
│              │    Store Layer      │                        │
│              │  ┌───────────────┐  │                        │
│              │  │   Memories    │  │  ← CRUD + FTS5 search  │
│              │  │   KV Store    │  │  ← generic key/value   │
│              │  │   Blob Store  │  │  ← SHA256 content-addr │
│              │  └───────────────┘  │                        │
│              └──────────┬──────────┘                        │
│                         ▼                                   │
│              ┌─────────────────────┐                        │
│              │   SQLite (WAL)      │                        │
│              │   memory.sqlite     │                        │
│              └─────────────────────┘                        │
└─────────────────────────────────────────────────────────────┘
```

---

## Features

- **Session persistence** — memories survive across agent sessions, restarts, and updates
- **Full-text search** — SQLite FTS5 powers both exact search and ranked recall
- **Intelligent recall** — BM25 relevance + importance weighting + recency decay + forgetting curve
- **Single binary** — pure Go with `modernc.org/sqlite` — no cgo, no node-gyp, no runtime deps
- **Secure by default** — loopback-only binding, HTTP Basic auth, constant-time password comparison
- **Desktop conventions** — WAL journal mode, CORS for `oc://renderer`, `XDG_STATE_HOME` integration — mirrors the desktop sidecar patterns
- **NDJSON backup** — full export/import for backup, migration, and portability
- **Key-value store** — generic KV table for app settings, auth tokens, and configuration
- **Blob storage** — SHA256 content-addressed blob table (currently internal-only, not exposed via CLI/HTTP/MCP)
- **Manual pruning** — garbage collection for low-importance, stale memories (`prune` command)

---

## Installation

### Build from Source

```bash
# Clone the repository
git clone https://github.com/scartheseller72-max/opencode-memory.git
cd opencode-memory

# Install dependencies
go mod tidy

# Build
go build -o opencode-memory .         # Linux / macOS
go build -o opencode-memory.exe .     # Windows
```

> **Requires:** Go 1.25+. The output binary is fully self-contained — no runtime dependencies.

### Cross-Compilation

Since the project uses pure Go (`modernc.org/sqlite`), cross-compilation works out of the box:

```bash
# Windows x64
GOOS=windows GOARCH=amd64 go build -o opencode-memory-win-x64.exe .

# Windows ARM64
GOOS=windows GOARCH=arm64 go build -o opencode-memory-win-arm64.exe .

# Linux x64
GOOS=linux GOARCH=amd64 go build -o opencode-memory-linux-x64 .

# macOS Apple Silicon
GOOS=darwin GOARCH=arm64 go build -o opencode-memory-darwin-arm64 .
```

Prebuilt Windows binaries are attached to each [GitHub release](https://github.com/scartheseller72-max/opencode-memory/releases).

---

## Quick Start

```bash
# 1. Store a memory
./opencode-memory add --kind fact --project "C:\src\myapp" \
  --title "Build command" --importance 4 \
  --content "The project builds with: npm run build -- --mode production"

# 2. Recall it later (ranked by relevance, importance, recency + forgetting curve)
./opencode-memory recall "how to build"

# 3. Exact full-text search
./opencode-memory search "npm run"

# 4. Start the HTTP API server
./opencode-memory serve --port 4124
#    → GET http://127.0.0.1:4124/healthz  (Basic auth: opencode:<password>)

# 5. Run as MCP server for the OpenCode agent
./opencode-memory mcp
```

---

## Configuration

### Database Location

The database path is resolved using this priority order:

| Priority | Source | Path |
|:--------:|:-------|:-----|
| **1** | `OPENCODE_MEMORY_DB` env var | Explicit override |
| **2** | `$XDG_STATE_HOME` | `$XDG_STATE_HOME/opencode-memory/memory.sqlite` |
| **3** | User config dir | `<os-config-dir>/opencode-memory/memory.sqlite` |

> **Note:** The desktop app sets `XDG_STATE_HOME` to its `userData` directory (see `preferAppEnv` in `packages/desktop/src/main/server.ts`), so memory lives inside the app's own data folder.

### Environment Variables

| Variable | Description | Default |
|:---------|:------------|:--------|
| `OPENCODE_MEMORY_DB` | Override the database file path | Auto-resolved (see above) |
| `OPENCODE_MEMORY_PASSWORD` | Override the HTTP API password | Auto-generated & persisted in KV store (`auth.password`) |

---

## CLI Reference

```
opencode-memory <command> [options]
```

| Command | Description | Example |
|:--------|:------------|:--------|
| `serve` | Start the HTTP API server | `opencode-memory serve --port 4124` |
| `mcp` | Start the MCP stdio server | `opencode-memory mcp` |
| `add` | Store a new memory | `opencode-memory add --content "..." --kind fact` |
| `get` | Retrieve a memory by ID | `opencode-memory get <id>` |
| `list` | List memories (newest first) | `opencode-memory list --project "myapp" --limit 10` |
| `search` | Full-text search | `opencode-memory search "build script"` |
| `recall` | Ranked recall (FTS + importance + recency) | `opencode-memory recall "API keys"` |
| `rm` | Delete a memory by ID | `opencode-memory rm <id>` |
| `stats` | Show store statistics | `opencode-memory stats` |
| `prune` | Remove old low-importance memories | `opencode-memory prune --older-than 90 --min-importance 2` |
| `kv` | Key-value operations | `opencode-memory kv set theme dark` |
| `export` | Export all data as NDJSON | `opencode-memory export backup.ndjson` |
| `import` | Import from NDJSON | `opencode-memory import backup.ndjson` |
| `version` | Print version | `opencode-memory version` |

### `add` Options

| Flag | Type | Default | Description |
|:-----|:-----|:--------|:------------|
| `--content` | string | *required* | Memory content (use `"-"` to read from stdin) |
| `--kind` | string | `note` | One of: `note`, `fact`, `decision`, `snippet`, `task` |
| `--project` | string | | Project/directory scope |
| `--session` | string | | Session identifier |
| `--title` | string | | Short title for the memory |
| `--importance` | int | `2` | Importance level (0–5) |
| `--metadata` | JSON | `{}` | Arbitrary structured metadata |

### `list` Options

| Flag | Type | Default | Description |
|:-----|:-----|:--------|:------------|
| `--project` | string | | Filter by project |
| `--session` | string | | Filter by session |
| `--kind` | string | | Filter by kind |
| `--limit` | int | `20` | Max results (cap 500) |
| `--offset` | int | `0` | Pagination offset |

### `search` Options

| Flag | Type | Default | Description |
|:-----|:-----|:--------|:------------|
| `QUERY` | string | *required* | Full-text search terms |
| `--project` | string | | Filter by project |
| `--kind` | string | | Filter by kind |
| `--limit` | int | `20` | Max results (cap 500) |

### `serve` Options

| Flag | Type | Default | Description |
|:-----|:-----|:--------|:------------|
| `--host` | string | `127.0.0.1` | Bind address |
| `--port` | int | `4124` | Listen port |
| `--password` | string | *auto* | Override auth password |
| `--db` | string | *auto* | Override database path |

---

## MCP Integration

### OpenCode Desktop Setup

Add `opencode-memory` as an MCP server in your OpenCode configuration. OpenCode reads MCP servers from `opencode.json` — either the global config at `~/.config/opencode/opencode.json` (Windows: `%APPDATA%\opencode\opencode.json`) or a project-level `opencode.json`:

```jsonc
// ~/.config/opencode/opencode.json  (global)  —  or ./opencode.json (project)
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "memory": {
      "type": "local",
      "command": ["C:\\path\\to\\opencode-memory.exe", "mcp"],
      "enabled": true
    }
  }
}
```

Once configured, the agent gains persistent memory across all sessions.

### MCP Tools

The MCP server (protocol version `2024-11-05`) exposes these tools over stdio JSON-RPC 2.0:

| Tool | Description | Required Params |
|:-----|:------------|:----------------|
| **`memory_store`** | Persist a memory (fact, decision, snippet, task note) | `content` |
| **`memory_recall`** | Ranked retrieval — FTS relevance + importance + recency + forgetting curve | *none* |
| **`memory_search`** | Exact full-text search, newest first | `q` |
| **`memory_list`** | List recent memories with optional filters | *none* |
| **`memory_update`** | Patch an existing memory's fields | `id` |
| **`memory_delete`** | Delete a memory by ID | `id` |
| **`memory_stats`** | Store statistics (count, kinds, projects, size) | *none* |
| **`memory_prune`** | Delete old low-importance memories | *none* |

#### `memory_store` — Full Schema

```json
{
  "content":    "string  (required) — The memory content. Be concrete and self-contained.",
  "kind":       "string  — note | fact | decision | snippet | task",
  "project":    "string  — Project/directory scope",
  "session":    "string  — Session identifier",
  "title":      "string  — Short title",
  "importance": "integer — 0–5 (default: 2)",
  "metadata":   "object  — Arbitrary structured metadata"
}
```

#### `memory_recall` — Full Schema

```json
{
  "query":          "string  — Full-text search query (empty = most recallable)",
  "project":        "string  — Restrict to one project",
  "limit":          "integer — Max results (default: 10, cap: 500)",
  "min_importance": "integer — Minimum importance threshold"
}
```

`memory_list` and `memory_search` default to a limit of 20 with the same cap of 500.

---

## HTTP API Reference

### Authentication

- **Method:** HTTP Basic Auth
- **Username:** `opencode`
- **Password:** Set via `OPENCODE_MEMORY_PASSWORD` env, `--password` flag, or auto-generated and persisted in the KV table
- **CORS:** Allows `oc://renderer` origin (the desktop renderer)
- **Binding:** Loopback only (`127.0.0.1`) by default
- **Password Comparison:** Constant-time to prevent timing attacks

### Endpoints

#### Health

| Method | Path | Description |
|:-------|:-----|:------------|
| `GET` | `/healthz` | Health check — returns `{"ok": true, "service": "opencode-memory", "version": "1.0.0"}` |

#### Memories

| Method | Path | Description | Body / Query |
|:-------|:-----|:------------|:-------------|
| `POST` | `/api/memories` | Create a memory | `{kind, project, session, title, content, importance, metadata}` |
| `GET` | `/api/memories` | List memories (newest first) | `?project=&session=&kind=&q=&limit=&offset=` |
| `GET` | `/api/memories/{id}` | Get a memory by ID | — |
| `PATCH` | `/api/memories/{id}` | Partial update | `{kind?, session?, project?, title?, content?, importance?, metadata?}` |
| `DELETE` | `/api/memories/{id}` | Delete a memory | — |

#### Recall & Search

| Method | Path | Description | Query |
|:-------|:-----|:------------|:------|
| `GET` | `/api/recall` | Ranked recall | `?q=&project=&limit=&min_importance=` |

#### Management

| Method | Path | Description | Body |
|:-------|:-----|:------------|:-----|
| `GET` | `/api/projects` | List distinct project names | — |
| `GET` | `/api/stats` | Store statistics | — |
| `POST` | `/api/prune` | Prune old memories | `{older_than_days?, min_importance?}` |

#### Import / Export

| Method | Path | Description | Format |
|:-------|:-----|:------------|:-------|
| `GET` | `/api/export` | Export all data | NDJSON (`application/x-ndjson`) |
| `POST` | `/api/import` | Import from NDJSON | NDJSON body |

#### Key-Value Store

| Method | Path | Description | Body |
|:-------|:-----|:------------|:-----|
| `GET` | `/api/kv/{key}` | Get a KV entry | — |
| `PUT` | `/api/kv/{key}` | Set a KV entry | `{"value": "..."}` |
| `DELETE` | `/api/kv/{key}` | Delete a KV entry | — |

### Example: cURL

```bash
PASSWORD="your-password"
BASE="http://127.0.0.1:4124"

# Create a memory
curl -s -u "opencode:$PASSWORD" -X POST "$BASE/api/memories" \
  -H "Content-Type: application/json" \
  -d '{"kind":"fact","content":"The API uses port 3000","importance":4}'

# Recall memories
curl -s -u "opencode:$PASSWORD" "$BASE/api/recall?q=API+port&limit=5"

# Health check
curl -s -u "opencode:$PASSWORD" "$BASE/healthz"
```

---

## Memory Model

### Schema

```sql
CREATE TABLE memory (
  id               TEXT PRIMARY KEY,        -- 32-char hex (crypto/rand)
  kind             TEXT NOT NULL DEFAULT 'note',
  project          TEXT,                    -- project/directory scope
  session          TEXT,                    -- session identifier
  title            TEXT NOT NULL DEFAULT '',
  content          TEXT NOT NULL,
  importance       INTEGER NOT NULL DEFAULT 2 CHECK (importance BETWEEN 0 AND 5),
  created_at       INTEGER NOT NULL,        -- unix millis
  updated_at       INTEGER NOT NULL,        -- unix millis
  last_recalled_at INTEGER,                 -- unix millis, NULL = never recalled
  metadata         TEXT NOT NULL DEFAULT '{}' -- JSON
);

-- FTS5 virtual table for full-text search over content + title
CREATE VIRTUAL TABLE memory_fts USING fts5(content, title, content='memory', content_rowid='rowid');
```

### Recall Algorithm

The recall system goes beyond simple text search. When a query is provided, memories are scored using a composite ranking:

```
score = bm25(memory_fts)
      - importance × 0.5                            -- boost high-importance
      - min(1.0, age_ms / 30_days_ms) × 0.1        -- slight recency boost
      + min(1.0, recall_age_ms / 30_days_ms)       -- forgetting curve
```

Lower scores rank first (SQLite `bm25` returns smaller values for better matches).

**Key behaviors:**
- **Recently recalled** memories **recede** — prevents the same memory from dominating
- **Never recalled** memories **surface** — ensures nothing stays buried forever
- **High importance** memories are boosted regardless of age
- **Recall touches** update `last_recalled_at`, creating a natural forgetting curve

When no query is provided, memories are ranked by:
1. Never-recalled memories first
2. Least recently recalled
3. Highest importance
4. Most recently updated

### Memory Kinds

| Kind | Use Case |
|:-----|:---------|
| `note` | General notes, observations |
| `fact` | Durable facts — user preferences, API keys, project configs |
| `decision` | Design decisions, architecture choices |
| `snippet` | Code snippets, command examples |
| `task` | Task notes, progress tracking |

---

## Storage Internals

The store layer is a single SQLite file (`memory.sqlite`) with the following settings:

| Feature | Implementation |
|:--------|:---------------|
| **Journal Mode** | WAL (Write-Ahead Logging) |
| **Synchronous** | NORMAL |
| **Busy Timeout** | 5000ms |
| **Foreign Keys** | Enabled |
| **Connection Pool** | Single connection (`MaxOpenConns=1`) — SQLite WAL prefers serialized access |
| **Blob Storage** | SHA256 content-addressed IDs, matching the desktop app's draft blob scheme (internal API only) |
| **KV Store** | Generic key-value with timestamps |
| **Auth Binding** | Loopback + Basic auth, mirroring the sidecar (`username: "opencode"`) |

> **Why no batched/deferred writes?** SQLite WAL + a single connection is fast enough for agent-scale traffic. The desktop app's 500ms flush debounce exists for its IPC-heavy UI — not needed server-side.

---

## Design Decisions

### Why Go instead of Rust?

| Consideration | Go | Rust |
|:--------------|:---|:-----|
| **HTTP Server** | `net/http` matches the desktop sidecar shape with zero framework code | Would need a framework (axum, actix) |
| **SQLite** | `modernc.org/sqlite` — pure Go, zero cgo | Would need a bundled C sqlite crate or toolchain |
| **Cross-compilation** | `GOOS=windows GOARCH=arm64 go build` — just works | Needs cross-compilation toolchains |
| **Binary Output** | Single static binary, no runtime deps | Same, but more build complexity |
| **Desktop Shipping** | OpenCode ships Windows x64 + ARM64; one `go build` per target | No advantage for this use case |

### Why SQLite?

- The desktop app already uses SQLite (`drafts.sqlite`) — consistent persistence model
- FTS5 provides full-text search without an external service
- WAL mode enables concurrent reads with a single writer
- Single file = trivial backup, migration, and portability

---

## Project Structure

```
opencode-memory/
├── main.go                     # Entry point — CLI routing & flag parsing
├── go.mod                      # Go module definition
├── go.sum                      # Dependency checksums
├── README.md                   # This file
├── LICENSE                     # MIT license
├── CHANGELOG.md                # Version history
├── CONTRIBUTING.md             # Contribution guidelines
├── SECURITY.md                 # Security policy
├── docs/
│   ├── architecture.md         # Schema, ranking formula, module layout
│   ├── http-api.md             # Full HTTP endpoint reference
│   ├── mcp-protocol.md         # MCP tools, JSON-RPC conventions, lifecycle
│   └── desktop-integration.md  # OpenCode Desktop integration details
└── internal/
    ├── store/
    │   └── store.go            # Storage layer — SQLite, CRUD, FTS5, recall ranking,
    │                           #   KV store, blob store, export/import
    ├── server/
    │   └── server.go           # HTTP API — REST endpoints, auth, CORS, health
    └── mcp/
        └── mcp.go              # MCP server — JSON-RPC 2.0 stdio, tool definitions
```

| Package | Lines | Responsibility |
|:--------|------:|:---------------|
| `main` | ~480 | CLI command dispatch, flag parsing, DB path resolution |
| `internal/store` | ~730 | SQLite schema, CRUD, FTS5 full-text search, ranked recall, KV, blobs, NDJSON export/import |
| `internal/server` | ~355 | HTTP API, Basic auth, CORS, health check, password management |
| `internal/mcp` | ~390 | MCP protocol handler, tool definitions, JSON-RPC 2.0 over stdio |

---

## Documentation

- [Architecture & storage](docs/architecture.md)
- [HTTP API reference](docs/http-api.md)
- [MCP protocol reference](docs/mcp-protocol.md)
- [Desktop integration guide](docs/desktop-integration.md)

---

## Acknowledgments

- [OpenCode](https://github.com/anomalyco/opencode) — the AI coding agent this project serves; its sidecar and draft-store conventions inspired the design
- [Model Context Protocol](https://modelcontextprotocol.io) — the protocol standard implemented by the `mcp` mode
- [modernc.org/sqlite](https://gitlab.com/cznic/sqlite) — pure-Go SQLite driver that keeps the binary cgo-free
- [SQLite](https://sqlite.org) — FTS5, WAL, and BM25 make the ranking algorithm possible

---

## License

[MIT](LICENSE)