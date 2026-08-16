# MCP Protocol Reference

The `mcp` mode implements a Model Context Protocol server over stdio
(JSON-RPC 2.0), protocol version `2024-11-05`. stdout carries protocol
messages only; all diagnostics go to stderr.

## Transport

- Newline-delimited JSON-RPC 2.0 messages over stdin/stdout.
- Messages are parsed with a `bufio.Scanner` (max 8 MiB per message).
- Invalid JSON messages are logged to stderr and skipped — the server never
  crashes on bad input.
- Notifications (`notifications/initialized`, `notifications/cancelled`) are
  consumed without a reply, per JSON-RPC 2.0 and MCP rules.

## Lifecycle

1. Client sends `initialize` -> server responds with:

   ```json
   {
     "protocolVersion": "2024-11-05",
     "capabilities": {"tools": {"listChanged": false}},
     "serverInfo": {"name": "opencode-memory", "version": "1.0.0"}
   }
   ```

2. Client sends `notifications/initialized` (no reply).
3. Client may now call `tools/list` and `tools/call`.

## Methods

| Method | Behavior |
|:-------|:---------|
| `initialize` | Protocol handshake (above) |
| `ping` | Returns `{}` |
| `tools/list` | Returns the 8 tool definitions below |
| `tools/call` | Dispatches to the named tool |
| anything else | JSON-RPC error `-32601 method not found` |

Tool-call failures return a JSON-RPC error `-32603` with the store error in
the message.

## Tools

### `memory_store`

Persist a memory.

| Param | Type | Notes |
|:------|:-----|:------|
| `content` | string | **required** |
| `kind` | string | `note` \| `fact` \| `decision` \| `snippet` \| `task` |
| `project` | string | optional |
| `session` | string | optional |
| `title` | string | optional |
| `importance` | int | 0–5, default 2 |
| `metadata` | object | optional |

Returns the created memory as JSON text.

### `memory_recall`

Ranked retrieval (BM25 + importance + recency + forgetting curve).

| Param | Type | Notes |
|:------|:-----|:------|
| `query` | string | empty = most recallable |
| `project` | string | optional |
| `limit` | int | default 10, cap 500 |
| `min_importance` | int | optional |

Touches `last_recalled_at` on results. Returns a JSON array of memories.

### `memory_search`

Exact FTS5 search, newest first.

| Param | Type | Notes |
|:------|:-----|:------|
| `q` | string | **required** |
| `project` | string | optional |
| `kind` | string | optional |
| `limit` | int | default 20, cap 500 |

### `memory_list`

Recent memories with filters.

| Param | Type | Notes |
|:------|:-----|:------|
| `project` | string | optional |
| `kind` | string | optional |
| `limit` | int | default 20, cap 500 |
| `offset` | int | default 0 |

### `memory_update`

Patch a memory by id.

| Param | Type | Notes |
|:------|:-----|:------|
| `id` | string | **required** |
| `title` / `content` / `kind` / `project` | string | optional |
| `importance` | int | optional, 0–5 |

### `memory_delete`

Delete a memory by id. Returns `"deleted"`.

### `memory_stats`

Store statistics as JSON (counts by kind, projects, KV entries, blob count,
size, oldest/newest, unrecalled).

### `memory_prune`

| Param | Type | Notes |
|:------|:-----|:------|
| `older_than_days` | int | default 90 |
| `min_importance` | int | default 2 — memories below this are candidates |

Returns `{"deleted": n}`.

## Example session

```json
{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test","version":"0"}}}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"memory_store","arguments":{"content":"The API port is 3000","kind":"fact","importance":4}}}
{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"memory_recall","arguments":{"query":"API port"}}}
```