# HTTP API Reference

The HTTP server is started with `opencode-memory serve`. All endpoints except
`OPTIONS` preflight require HTTP Basic auth.

## Authentication

- **Scheme:** HTTP Basic
- **Username:** `opencode`
- **Password:** in order of precedence:
  1. `OPENCODE_MEMORY_PASSWORD` environment variable
  2. `--password` flag
  3. Auto-generated, persisted in the KV table under `auth.password`
- **Comparison:** constant-time
- **Binding:** loopback only by default (`127.0.0.1`)
- **CORS:** `Access-Control-Allow-Origin: oc://renderer` on every response

Unauthorized requests get `401` with a `WWW-Authenticate: Basic realm="opencode-memory"` header. Errors are always `{"error": "..."}`.

## Endpoints

### `GET /healthz`

```json
{"ok": true, "service": "opencode-memory", "version": "1.0.0"}
```

### Memories

#### `POST /api/memories` — create

Body:

```json
{
  "kind": "fact",
  "project": "C:\\src\\myapp",
  "session": "sess_123",
  "title": "Build command",
  "content": "npm run build -- --mode production",
  "importance": 4,
  "metadata": {"team": "core"}
}
```

Returns `201` with the created memory (including the generated `id`).

#### `GET /api/memories` — list

Query params: `project`, `session`, `kind`, `q` (FTS5 full-text match),
`limit` (default 50, cap 500), `offset`.

Ordered newest first. When `q` is present, only FTS5 matches are returned.

#### `GET /api/memories/{id}` — get

Returns the memory, or `404` if not found.

#### `PATCH /api/memories/{id}` — partial update

Body — all fields optional, only present fields are patched:

```json
{"kind": "decision", "title": "New title", "content": "...", "importance": 3, "project": "...", "session": "...", "metadata": {}}
```

Returns the updated memory.

#### `DELETE /api/memories/{id}`

Returns `204` on success, `404` if not found.

### `GET /api/recall` — ranked recall

Query params: `q` (empty = most recallable), `project`, `limit` (default 10,
cap 500), `min_importance`.

Returns memories ranked by BM25 + importance + recency + forgetting curve
(see [architecture.md](architecture.md)). Touches `last_recalled_at` on every
returned memory.

### Management

| Method | Path | Notes |
|:-------|:-----|:------|
| `GET` | `/api/projects` | Distinct project names, most recently updated first |
| `GET` | `/api/stats` | Counts by kind, projects, KV entries, blob count, size, oldest/newest, unrecalled count |
| `POST` | `/api/prune` | Body `{"older_than_days": 90, "min_importance": 2}`; deletes memories with `importance < min_importance` updated before the cutoff. Returns `{"deleted": n}` |

### Import / Export

| Method | Path | Notes |
|:-------|:-----|:------|
| `GET` | `/api/export` | All memories + KV entries as NDJSON, `Content-Type: application/x-ndjson` |
| `POST` | `/api/import` | Body is NDJSON from export; returns `{"imported": n}` |

### Key-Value Store

| Method | Path | Body | Returns |
|:-------|:-----|:-----|:--------|
| `GET` | `/api/kv/{key}` | — | `{"key": "...", "value": "..."}` (404 if missing) |
| `PUT` | `/api/kv/{key}` | `{"value": "..."}` | `204` |
| `DELETE` | `/api/kv/{key}` | — | `204` |

## Worked example

```bash
BASE="http://127.0.0.1:4124"
AUTH="-u opencode:$(opencode-memory kv get auth.password)"

# health
curl -s $AUTH "$BASE/healthz"

# create
curl -s $AUTH -X POST "$BASE/api/memories" -H "Content-Type: application/json" \
  -d '{"kind":"fact","content":"Port 3000 is the API","importance":4}'

# recall
curl -s $AUTH "$BASE/api/recall?q=port&limit=5"

# stats
curl -s $AUTH "$BASE/api/stats"
```