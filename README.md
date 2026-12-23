# clicore

Shared core for a fleet of command line tools (`ddx`, `otx`, `gx`, `stx`,
`kv`, `mbx`, `gumlet`, `ga-cli`, `merchant-cli`). It encodes the
fleet's correct conventions **once** so each tool stops hand-copying — and
silently diverging on — the same four-layer scaffold.

```
go get github.com/nicolasacchi/clicore@latest
```

## Packages

| Package | What it gives you |
|---------|-------------------|
| `httpclient` | Retry loop (max 3, exp backoff + jitter, `Retry-After`) with two safety fixes baked in: **never retry POST/PATCH on a network error** (a mid-flight failure may already have committed the write) and **never retry a permanent error** (TLS/x509, DNS NXDOMAIN, ctx cancel). 429 is retried for any method; 5xx only for idempotent methods and POSTs marked read-only (`WithReadOnlyPOST`) — see `ShouldRetryStatus`. `Retry-After` is capped at 60s. An answer cut off in transit is an error, and only a read is sent again. Pluggable `Authorizer` (bearer/basic/header + refresh-on-401). |
| `config` | TOML multi-project store with **atomic `Save()`** (temp file + `os.Rename`, so an interrupted encode never corrupts a config that holds credentials), `0700`/`0600` perms, `FirstNonEmpty` (flag>env>file), `MaskSecret`, `SafeParseError` (a parse error names the line and never quotes the file). |
| `output` | `AgentMode` (`CLAUDECODE`), `IsJSON` (TTY/`--json`/`--jq`), `ResolveLimit` + `CapRows` + `TruncatedMarker` (+ `CapAgentArrayFlag`, whose stderr hint names the tool's own limit flag, and `CapAgentArrayFlagQuiet`, which drops the hint when the tool's `--quiet` is set) so every tool gets the agent row-cap + `{"truncated":true,"shown":N,"total":M}` marker for free. |
| `evidence` | How a tool states whether its answer is complete: `yes`, `no` or `unknown` (the default). A tool reports facts about its rows (`Below`, `OfTotal`, `NoNextPage`, `TrimProbe`, …) and cannot set the answer itself. `Guard` refuses to print a cut answer as raw data. See [Evidence](#evidence). |
| `output.Render` | Prints data with its evidence: guard, then `--jq`, then the opt-in `{"ok":true,"meta":{…},"data":…}` envelope. |
| `receipts` | Local usage log, **off by default**. See [Receipts](#receipts). |
| `cierrors` | Canonical `APIError{Status,Kind,Detail,Hint}` + the **single fleet exit-code table** (`ExitCode()`), `KindForStatus`. |
| `confirm` | Write-safety gate: `Require`/`Gate` refuse destructive verbs unless `--yes`, returning a `write_locked` `cierrors.APIError` (exit 6); `--dry-run` previews; `DryRun` formats the fleet DRY-RUN contract for a client chokepoint. No cobra dependency — pass primitives + `cmd.OutOrStdout()`. |
| `redact` | Masks credential keys + email/phone PII in `--verbose` request/response bodies and URLs (`Body`/`URL`/`Token`). |
| `cobrahelp` | `Compact` replaces the full "Global Flags" block, which cobra repeats on every subcommand page, with a few lines: names, shorthands, value types, defaults. They come from the flag definitions; the root's help keeps all descriptions, and a persistent flag of a group command keeps its full line. `Execute` (or `ExecuteContext`) replaces `root.Execute` and also fails on an unknown subcommand of a group, for which cobra prints a help page and reports success. The only package that imports cobra. |

## Exit-code table (canonical, via `cierrors.APIError.ExitCode()`)

| Code | Meaning |
|------|---------|
| 0 | success |
| 1 | generic / network |
| 2 | auth_failed / forbidden (401, 403) |
| 3 | validation (400, 409, 422, bad args); `incomplete` (a cut answer was refused, see [Evidence](#evidence)) |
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

## Evidence

A list of 100 rows does not say whether there are 100 rows or 10,000. A tool that
opts in prints the statement next to the data:

```json
{"ok":true,
 "meta":{"tool":"tool","version":"v1.0.0","command":"tool items list",
         "complete":"no","reason":"100 of 412 rows shown","shown":100,"total":412,
         "cut_by":"agent_cap","sampled":"unknown","next":"--limit 412"},
 "data":["…100 rows…"]}
```

| Field | Meaning |
|-------|---------|
| `complete` | `yes`, `no` or `unknown`. `yes` needs a proof: fewer rows than the limit, a total, no next page. **Exactly the limit is `unknown`** |
| `reason` | why `complete` has its value |
| `shown`, `total` | rows in the answer before any `--jq`; rows that exist, when known: left out for a sampled answer, unless the source gave it |
| `cut_by` | the limit that cut the answer (`no`), or that may have cut it (`unknown`, or `no` only because the answer is sampled: see `reason`) |
| `next` | what to pass to get the rest |
| `order`, `timezone`, `newest_event_at` | as stated by the tool |
| `sampled` | `yes`, `no` or `unknown`. A sampled answer is always `complete: no` |
| `window.requested`, `window.returned` | the time window asked for, and the one the source answered for |
| `empty_means`, `empty_reason` | only without rows: `zero` (needs a reason and a complete answer), `no_data` or `unknown` |

A field that is not there was not stated. `complete` and `sampled` are always
there. `ok` is always true: failures keep the form that each tool already has.

**`--jq` works on `data`**, with or without the envelope, so filters do not change.

**A cut answer is not printed as raw data.** With `--raw`, `--jq` or `--csv` the
reader sees rows only, and pipes hide stderr and exit codes. So when a limit that
the caller did not choose cut the answer, or may have, `Guard` prints no data and
returns an error (kind `incomplete`, exit 3) that names the flag to pass. An
explicit limit or `--allow-partial` prints the rows. This also holds with the
envelope on, because the result of a filter such as a count looks whole.

## Receipts

A tool that uses `receipts` can keep a local log of its calls, to count which
commands are used and how many answers were cut. **It is off until you turn it
on** with `CLICORE_RECEIPTS=1` (also `true`, `yes`, `on`); unset it, or set any
other value such as `0`, to turn it off. Nothing is ever sent anywhere.

- **Where:** `$XDG_STATE_HOME/clicore/receipts.jsonl`, by default
  `~/.local/state/clicore/receipts.jsonl`, readable by you only (`0600`). At
  10 MB it becomes `receipts.jsonl.1`, in place of the older one, so the two take
  about 20 MB at most. Delete them whenever you like.
- **What:** one JSON line per call: start time, tool, version, command path
  (`tool items list`), names of the flags used, exit code, `complete`, output
  bytes, duration, and the value of `CLAUDE_CODE_SESSION_ID` when it is set, which
  links the calls of one agent session.
- **Never:** argument or flag values, queries, hosts, error text, credentials.
- A receipt that cannot be written is dropped without a message. It never changes
  the output or the exit code, and holds the command up for 100 ms at most.

```sh
# answers by command and completeness
jq -r '[.command, .complete] | @tsv' ~/.local/state/clicore/receipts.jsonl | sort | uniq -c
```

## Migrating a tool

See [`MIGRATION.md`](MIGRATION.md). One PR per tool, lowest-risk first, each
gated by `go test ./...` staying green.
