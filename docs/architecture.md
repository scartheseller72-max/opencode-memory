# Architecture

## Module layout

```
main.go                       CLI entry point: command dispatch, flag parsing,
                              database path resolution
internal/store/store.go       SQLite storage layer: schema, CRUD, FTS5 search,
                              ranked recall, KV store, blob store, NDJSON
                              export/import
internal/server/server.go     HTTP API: routing, Basic auth, CORS, health check,
                              password management
internal/mcp/mcp.go           MCP server: JSON-RPC 2.0 over stdio, lifecycle,
                              tool definitions and dispatch
```

Dependency direction is strictly one-way: `main` -> `internal/*`, and
`internal/{server,mcp}` -> `internal/store`. The store package knows nothing
about HTTP or the MCP protocol, and the two protocol layers never import each
other. This keeps the ranking logic testable in isolation.

## Database schema

One SQLite file (`memory.sqlite`) with three tables plus an FTS5 index:

```sql
CREATE TABLE memory (
  id               TEXT PRIMARY KEY,           -- 32-char hex, crypto/rand
  kind             TEXT NOT NULL DEFAULT 'note',
  project          TEXT,
  session          TEXT,
  title            TEXT NOT NULL DEFAULT '',
  content          TEXT NOT NULL,
  importance       INTEGER NOT NULL DEFAULT 2 CHECK (importance BETWEEN 0 AND 5),
  created_at       INTEGER NOT NULL,           -- unix millis
  updated_at       INTEGER NOT NULL,           -- unix millis
  last_recalled_at INTEGER,                    -- unix millis, NULL = never recalled
  metadata         TEXT NOT NULL DEFAULT '{}'  -- JSON document
);

CREATE TABLE kv (
  key        TEXT PRIMARY KEY,
  value      TEXT NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE blob (
  id         TEXT PRIMARY KEY,                 -- sha256 hex of content
  data       BLOB NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE VIRTUAL TABLE memory_fts USING fts5(
  content, title,
  content='memory', content_rowid='rowid'
);
```

Three triggers keep `memory_fts` in sync with `memory` on insert, update, and
delete (external-content FTS5 tables have no automatic synchronization).

Indexes: `project`, `kind`, `updated_at`, `last_recalled_at`.

## Storage settings

The store is opened with (via `modernc.org/sqlite` DSN pragmas):

| Setting | Value | Why |
|:--------|:------|:----|
| `journal_mode` | `WAL` | Concurrent readers with a single writer; crash-safe |
| `synchronous` | `NORMAL` | Durability vs. performance trade-off, standard for WAL |
| `busy_timeout` | `5000` | 5s wait instead of instant `SQLITE_BUSY` |
| `foreign_keys` | `1` | Enforced (no FKs currently declared) |
| `MaxOpenConns` | `1` | SQLite WAL prefers serialized access; avoids lock contention |

## Recall ranking

### With a query (FTS5 path)

`internal/store/store.go` builds this ordering for `recall`:

```sql
ORDER BY (
  bm25(memory_fts)
  - m.importance * 0.5
  - MIN(1.0, (now - m.created_at) / 2592000000.0) * 0.1
  + MIN(1.0, (now - m.last_recalled_at) / 2592000000.0)
) ASC
```

`2592000000` is 30 days in unix millis. Lower final scores rank first
(SQLite's `bm25()` returns smaller values for better matches):

- `- importance * 0.5` — high-importance memories are pulled up.
- `- min(1, age/30d) * 0.1` — very recent memories get a small boost.
- `+ min(1, recall_age/30d)` — the forgetting curve: memories not recalled
  for a while surface; recently recalled ones recede.

Every memory returned by recall gets its `last_recalled_at` touched.

### Without a query

```sql
ORDER BY
  CASE WHEN last_recalled_at IS NULL THEN 1 ELSE 0 END,  -- never recalled first
  COALESCE(last_recalled_at, 0) ASC,                     -- least recently recalled
  importance DESC,
  updated_at DESC
```

### Search vs. recall

| | `search` / `list?q=` | `recall` |
|:--|:--|:--|
| Index | FTS5 exact match | FTS5 exact match |
| Ordering | `updated_at DESC` | BM25 + importance + recency + forgetting |
| Touches `last_recalled_at` | no | yes |
| Intended use | finding a specific memory | context retrieval for the agent |

## Query sanitization

User input is never interpolated raw into an FTS5 `MATCH` expression.
`ftsQuery()` splits the input on non-alphanumeric runes and double-quotes
every token, so punctuation cannot break out of the match expression.

## Export / import format

NDJSON (newline-delimited JSON), one record per line:

```json
{"type":"memory","memory":{...Memory...}}
{"type":"kv","key":"auth.password","value":"..."}
```

Import ignores the original IDs and timestamps — records are re-created with
fresh values, so a restore changes `created_at`/`updated_at`. Blobs are not
part of the export format.

## Concurrency

The store uses a single `*sql.DB` connection (`MaxOpenConns=1`), so all
operations are serialized at the driver level. This is deliberate: agent-scale
traffic is low, and SQLite + WAL handles serialized writes comfortably. It
also makes the MCP server and HTTP server safe to run against the same
database — although the binary is a single process, two processes (e.g. two
CLI invocations) can share one database file safely thanks to WAL.