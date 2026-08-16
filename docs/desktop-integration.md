# OpenCode Desktop Integration

This guide explains how `opencode-memory` plugs into the
[OpenCode Desktop](https://github.com/anomalyco/opencode) app (the desktop
shell for the opencode agent). Facts below were verified against the desktop
source (`packages/desktop/src/main/`) as of 2026.

## What the desktop app does

- **User data directory** (`userData`): `join(appData, "ai.opencode.desktop")`
  — i.e. `%APPDATA%\ai.opencode.desktop` on Windows,
  `~/.config/ai.opencode.desktop` on Linux.
- **`XDG_STATE_HOME`**: the desktop's `preferAppEnv()` sets
  `XDG_STATE_HOME` to its `userData` path before spawning child processes.
  This is why `opencode-memory` automatically stores its database inside the
  app's data folder: `$XDG_STATE_HOME/opencode-memory/memory.sqlite`.
- **Sidecar HTTP server**: loopback-only, HTTP Basic auth with username
  `opencode`, auto-generated password, and CORS allowing the `oc://renderer`
  origin — the same conventions `opencode-memory serve` mirrors. The desktop
  polls `/api/health` and `/global/health` on its own sidecar port (the
  memory server uses `/healthz`).
- **Draft store**: the desktop's `drafts.sqlite` uses WAL journal mode with
  `document` and `blob` tables and SHA256 blob IDs — the persistence patterns
  the store layer of this project mirrors.

## Configuring opencode-memory as an MCP server

MCP servers are declared in `opencode.json` — either the global config
(`~/.config/opencode/opencode.json`, or `%APPDATA%\opencode\opencode.json`
on Windows) or a project-level `opencode.json`. The desktop app does **not**
read a `config.json` inside `userData` for MCP servers.

```jsonc
// ~/.config/opencode/opencode.json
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

The schema (`https://opencode.ai/config.json`) validates `type: "local"`
with a `command` array; `enabled`, `cwd`, `environment`, and `timeout` are
optional.

## HTTP integration

`opencode-memory serve` is a standalone alternative to the agent's memory
needs when you want to call the store from your own code or the desktop
renderer:

```bash
opencode-memory serve --port 4124
```

- Loopback only, Basic auth `opencode:<password>`, CORS for `oc://renderer`.
- Password resolution order: `OPENCODE_MEMORY_PASSWORD` env, `--password`
  flag, then the auto-generated value persisted in the KV table under
  `auth.password`.
- Health: `GET /healthz`.

See [http-api.md](http-api.md) for the full endpoint reference.

## Database path resolution

| Priority | Source | Result |
|:--------:|:-------|:-------|
| 1 | `OPENCODE_MEMORY_DB` | Exact path given |
| 2 | `XDG_STATE_HOME` | `$XDG_STATE_HOME/opencode-memory/memory.sqlite` |
| 3 | OS user config dir | `<config-dir>/opencode-memory/memory.sqlite` |

Because the desktop sets `XDG_STATE_HOME` to its `userData` folder, running
the binary from the desktop context stores memory at
`%APPDATA%\ai.opencode.desktop\opencode-memory\memory.sqlite` (Windows).

## Verifying the integration

```bash
# 1. Check the agent can call the tools (if MCP is configured)
opencode-memory mcp   # interactively; type a tools/list call

# 2. Check the HTTP side
opencode-memory serve --port 4124
curl -s -u opencode:PASSWORD http://127.0.0.1:4124/healthz

# 3. Confirm the database lands in the expected place
opencode-memory stats   # prints db_path
```