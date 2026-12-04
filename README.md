# clicore

Shared core for the 1000farmacie custom CLI fleet (`ddx`, `otx`, `gx`, `stx`,
`kv`, `mbx`, `gumlet`, `ga-cli`, `merchant-cli`). It encodes the
fleet's correct conventions **once** so each tool stops hand-copying — and
silently diverging on — the same four-layer scaffold.

```
go get github.com/nicolasacchi/clicore@latest
```

## Packages

| Package | What it gives you |
|---------|-------------------|
| `httpclient` | Retry loop (max 3, exp backoff + jitter, `Retry-After`) with two safety fixes baked in: **never retry POST/PATCH on a network error** (a mid-flight failure may already have committed the write) and **never retry a permanent error** (TLS/x509, DNS NXDOMAIN, ctx cancel). 429 is retried for any method; 5xx only for idempotent methods and POSTs marked read-only (`WithReadOnlyPOST`) — see `ShouldRetryStatus`. `Retry-After` is capped at 60s. Pluggable `Authorizer` (bearer/basic/header + refresh-on-401). |
| `config` | TOML multi-project store with **atomic `Save()`** (temp file + `os.Rename`, so an interrupted encode never corrupts a config that holds credentials), `0700`/`0600` perms, `FirstNonEmpty` (flag>env>file), `MaskSecret`. |
| `output` | `AgentMode` (`CLAUDECODE`), `IsJSON` (TTY/`--json`/`--jq`), `ResolveLimit` + `CapRows` + `TruncatedMarker` (+ `CapAgentArrayFlag`, whose stderr hint names the tool's own limit flag) so every tool gets the agent row-cap + `{"truncated":true,"shown":N,"total":M}` marker for free. |
| `cierrors` | Canonical `APIError{Status,Kind,Detail,Hint}` + the **single fleet exit-code table** (`ExitCode()`), `KindForStatus`. |
| `confirm` | Write-safety gate: `Require`/`Gate` refuse destructive verbs unless `--yes`, returning a `write_locked` `cierrors.APIError` (exit 6); `--dry-run` previews; `DryRun` formats the fleet DRY-RUN contract for a client chokepoint. No cobra dependency — pass primitives + `cmd.OutOrStdout()`. |
| `redact` | Masks credential keys + email/phone PII in `--verbose` request/response bodies and URLs (`Body`/`URL`/`Token`). |

## Exit-code table (canonical, via `cierrors.APIError.ExitCode()`)

| Code | Meaning |
|------|---------|
| 0 | success |
| 1 | generic / network |
| 2 | auth_failed / forbidden (401, 403) |
| 3 | validation (400, 409, 422, bad args) |
| 4 | not_found (404) |
| 5 | rate_limited (429) |
| 6 | write_locked / deprecated_endpoint (refused mutation) |
| 7 | async_timeout |

## Fleet contracts

**RETRY RULE.** Transport/network errors and timeouts may be retried only for
idempotent methods (GET, HEAD, PUT, DELETE, OPTIONS) and POSTs explicitly marked
read-only (search / aggregate / query endpoints). HTTP 429 may be retried for any
method. HTTP 5xx may be retried only for idempotent methods and read-only POSTs
(a 502/504 from a gateway can follow a committed write). Cap any `Retry-After`
wait at 60s. Helpers: `httpclient.ShouldRetryNetwork`, `httpclient.ShouldRetryStatus`.

**DRY-RUN RULE.** With the global `--dry-run` flag set, NO state-changing request
may be sent by ANY command: print the intended mutation (method, path/operation,
body) and exit 0. Reads keep working. Enforce it at a single chokepoint in the
client layer keyed on an explicit notion of "write" (never a blanket non-GET
rule: some reads are POSTs), keep the per-verb `--yes` gates unchanged, and add a
test that walks the whole cobra tree with a fake transport and `--dry-run` and
fails if any write is sent. Helper: `confirm.DryRun`.

## Migrating a tool

See [`MIGRATION.md`](MIGRATION.md). One PR per tool, lowest-risk first, each
gated by `go test ./...` staying green.

Origin: the 2026-05-29 CLI fleet review (`platform_context/ideas/cli-fleet-review/`),
fix `cli-fleet-shared-core-go-module`.
