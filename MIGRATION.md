# Migrating a CLI onto clicore

Apply per tool, **one PR each, lowest-risk first**. Each PR keeps the tool's own
`go test ./...` green and adds the smoke checks below. clicore is published at
`github.com/nicolasacchi/clicore` — consumers `require` it; while the
fleet is vendored in one repository you may instead add a `replace` to a local checkout.

## Order

1. **otx, mbx** — already shaped like the target; pure refactor that proves the
   seams. otx gains the atomic-write fix for free.
2. **stx** — payoff PRs: delete the local `shouldRetryNetwork`
   (`return err != nil`) and adopt `clicore/httpclient` → closes the
   retry-on-non-idempotent-POST and retry-on-permanent-error bugs at once.
3. **ddx, kv, gumlet, ga-cli, merchant-cli** — inherit CLAUDECODE caps +
   structured error kind + canonical exit codes by construction.
4. **gx** — keep its GraphQL specifics; adopt `clicore/{config,output,cierrors}`.

Already shipped fleet-wide (do **not** re-copy — replace the per-tool copies
with the clicore packages during migration): the `redact` and `confirm`
packages, and `write_locked`→exit 6.

## Per-tool checklist

- [ ] `require github.com/nicolasacchi/clicore <version>` in `go.mod`; normalize the `go 1.26.x` directive (drift was 1.26.1 vs 1.26.2).
- [ ] Replace `internal/client` retry loop with `httpclient.Client` + an `Authorizer` (bearer/header). Delete any `shouldRetryNetwork`.
- [ ] Replace `internal/config` `Save` with `config.Save` (atomic). Keep tool-specific project fields by embedding or extending `config.Project`.
- [ ] Route list output via `output.ResolveLimit` + `output.CapRows` + `output.TruncatedMarker`.
- [ ] Map errors to `cierrors.APIError`; `main.go` exits via `.ExitCode()`.
- [ ] Replace the local `internal/redact` and `internal/commands/confirm.go` with `clicore/redact` and `clicore/confirm`.
- [ ] Call `cobrahelp.Compact` after the global flags are defined, with a short text for the flags whose value needs one, and test one help page.
- [ ] Start the tool with `cobrahelp.Execute(root)`, or `cobrahelp.ExecuteContext(ctx, root)` where the commands use a context, and test that a wrong word after a group is an error.
- [ ] Drop the per-tool CI Go pin; the shared `ci.yml` uses `go-version-file: go.mod`.

## Adopting evidence and receipts (opt-in)

Nothing changes for a tool that only upgrades clicore. To opt in, one command at
a time:

- [ ] Add `--evidence` and `--allow-partial`.
- [ ] After the fetch: `ev := evidence.New(tool, version, cmd.CommandPath())`, then
      `ev.Observe(…)` once **for each limit** between the source and the user: the
      tool's flag, a limit inside the query, the server's own cap. The worst wins.
- [ ] Mark each limit with `.Chosen(cmd.Flags().Changed("limit"))` and with
      `.Flag("--limit")` or `.More("--all")`, so that the error and `next` name the
      right way out.
- [ ] Rows dropped by the tool itself (agent cap): `ev.CapTo("agent_cap", n, "--limit")`.
- [ ] Prefer a total or a next-page mark. Otherwise ask for one row more
      (`evidence.Probe`, `evidence.TrimProbe`): it tells "exactly the limit" from "cut".
- [ ] Print through `output.Render`, which returns bytes for the tool's own
      printer. Pass the tool's `--jq` as `Filter`, and no longer to the printer. For
      CSV, call `Guard.Check` before the first byte.
- [ ] `EmptyIsZero` only when the source would have counted the events: a
      misspelled filter also gives an empty answer.
- [ ] `main.go` must take the exit code from any error with `ExitCode() int`
      (`errors.As`), not only from the tool's own error type.
- [ ] Receipts: `receipts.Start` in `main`, `SetCommand` from the command that ran
      (see the package example), `SetEvidence`, `AddOutput`, then `Finish(code)`
      before `os.Exit`. Say in the tool's README that they exist and are off.

Two traps found while trying this on real tools:

- **The limit asked for may not be the limit applied.** One server ignored a
  smaller limit and used its own cap for a larger one. Fewer rows than the limit
  is then no proof: observe the server's cap as well.
- **A fixture must count as the source does**: test exactly the limit, one row more
  and the server's cap.

```sh
<tool> <list-cmd> --evidence | jq '.meta.complete, .meta.reason'
<tool> <long-list-cmd> --jq '#'; echo $?   # agent shell: no data, exit 3, names the flag
CLICORE_RECEIPTS=1 XDG_STATE_HOME=$PWD/state <tool> <list-cmd> >/dev/null; cat state/clicore/receipts.jsonl
```

## Smoke checks (per tool, after migrating)

```sh
# agent row-cap marker present when a list exceeds the cap
CLAUDECODE=1 <tool> <list-cmd> --json | jq '.truncated'

# atomic write: kill mid config-add leaves the prior config.toml intact
<tool> config add tmp --api-key x & sleep 0.05; kill -9 $!; <tool> config list
```

## Fleet-wide acceptance (run from the folder that holds the tools once all tools migrate)

```sh
grep -rnE 'func shouldRetry|StatusCode >= 500|StatusTooManyRequests' */internal/client/   # 0 hits: retry decisions go through httpclient.ShouldRetry{Network,Status}
grep -rn 'dry-run\|DryRun' */internal/client/                                         # every client has the DRY-RUN chokepoint (confirm.DryRun)
grep -rn 'O_TRUNC'           */internal/config/    # 0 hits
```

## Fleet contracts

Every migrated tool must honour the RETRY RULE and DRY-RUN RULE documented in
[`README.md`](README.md#fleet-contracts) (`httpclient.ShouldRetryStatus`,
`confirm.DryRun`).
