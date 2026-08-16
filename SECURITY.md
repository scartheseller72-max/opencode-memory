# Security Policy

## Supported versions

| Version | Supported |
|:--------|:----------|
| 1.x     | Yes       |

## Threat model

`opencode-memory` is a **local, single-user** tool. It binds to the loopback
interface only and is designed to be reachable only from the machine it runs
on. It is not a network service and should not be exposed to other hosts.

The design assumes:

- The machine itself is trusted.
- Anyone with shell access to the machine can read the SQLite database file
  directly, so the HTTP password protects the API surface, not the data at
  rest. There is no encryption at rest — do not store secrets in memory
  content that you would not store in a plain text file.
- The database may contain sensitive information (API keys, preferences,
  code snippets). Treat backups (NDJSON exports) as sensitive data.

## Security properties

- **Loopback only** — the HTTP server binds to `127.0.0.1` by default.
- **HTTP Basic auth** — username `opencode`, password from the
  `OPENCODE_MEMORY_PASSWORD` env var, the `--password` flag, or
  auto-generated and persisted in the KV table (`auth.password`).
- **Constant-time password comparison** — avoids timing side channels on the
  password value itself.
- **FTS5 query sanitization** — user input to the full-text search is quoted
  before being used in a `MATCH` expression, preventing FTS5 syntax injection.
- **CORS** — the `Access-Control-Allow-Origin` header is set to
  `oc://renderer`, restricting browser-origin access to the desktop renderer.

## Reporting a vulnerability

Please **do not** open a public issue for security problems. Report privately
to the repository maintainer via GitHub's private vulnerability reporting
feature (Security tab -> Report a vulnerability), or by opening an issue
titled `[SECURITY]` with details kept minimal.

Include:

- Affected version(s).
- Steps to reproduce.
- Impact assessment.
- (Optional) suggested fix.

## Password handling note

The password is printed to the server log at startup (see `main.go`) so you
can use it with `curl`. If this is a concern, always set
`OPENCODE_MEMORY_PASSWORD` explicitly so the generated value is never used.