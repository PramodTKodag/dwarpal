# Spike: user-level OTLP settings and `otelHeadersHelper`

Task 1 of `docs/superpowers/plans/2026-12-09-solo-onboarding.md`. It answers the spec's
"Checks before the plan commits to the design" 1-3. No product code was written or changed.

## Environment

| Item | Value |
|---|---|
| Date | 2026-12-10 |
| Claude Code | 2.1.337 |
| OS | macOS 27.2, arm64 |
| dwarpal | 0.0.1-next (`2b669dd`), host binary from `make release-snapshot` |
| Receiver | `127.0.0.1:4318` plain HTTP, token created with `token create` |

## Procedure

- Backed up the real `~/.claude/settings.json` (byte-compared), then merged the six telemetry
  `env` keys plus `otelHeadersHelper` into it. No managed settings file and no shell `OTEL_*`
  variable existed.
- The helper is `helper.sh --token-file <path>` in a directory with a space in its name
  (`/tmp/dwarpal spike`). It reads the token file and prints `{"Authorization":"Bearer ..."}`. It also
  appends the run time (never the token) to `helper-runs.log`.
- Checks (a) and (b) used a real interactive `claude` session against the user-level file.
  Checks (c) to (f) used headless `claude -p` runs, with the endpoint (and, for (d) and (f), the
  helper) overridden per run through `--settings`. This left the receiver and the user file alone.
- Afterwards `settings.json` was restored from the backup and byte-compared ("restore verified").

## Results

| Check | Result | Evidence |
|---|---|---|
| (a) Env plus `otelHeadersHelper` in user-level `settings.json` deliver authenticated events | PASS | The interactive session logged `ingested` lines (23, 4 and 4 events) and no `status":401`. A captured request carried the helper's exact token. |
| (b) Helper runs through a shell, quoted arguments, path with a space | PASS | `helper-runs.log` gained a line at session start. The settings value was `'/tmp/dwarpal spike/helper.sh' --token-file '/tmp/dwarpal spike/token'`. |
| (c) Receiver down | PASS, no hard failure | `claude -p` with nothing listening exited 0 after 7 s, printed nothing about telemetry and answered normally. When a receiver was started mid-session, later events arrived. The session-start batch (18 events) sent during the outage was **dropped, not delivered late**. |
| (d) Header precedence | Helper won | With `OTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer dwp_wrong` set, the single outgoing `Authorization` header equalled the helper's token. Caveat: the static header was set through `--settings`, not the same user-level file as the helper. |
| (e) Wire format | PASS | `POST /v1/logs`, `Host: 127.0.0.1:<port>` (port included), no `Origin` header, `Content-Type: application/x-protobuf`, `User-Agent: OTel-OTLP-Exporter-JavaScript/0.208.0`. |
| (f) Helper timing and caching | PASS | The helper ran once at session start. After `token rotate` in a running session, the session kept sending the cached old token and got three 401s in about 20 s. The default refresh is 1,740,000 ms (29 min). With `CLAUDE_CODE_OTEL_HEADERS_HELPER_DEBOUNCE_MS=2000` the helper re-ran on later exports and the rotated token was accepted with no 401. |

Not covered by this spike: an approved permission pop-up reaching the learner. The interactive
session's `suggest` showed "Human-approved prompts by tool: none", because the `touch` pop-up
was not approved. Headless runs cannot show pop-ups.

Environment observation: an OrbStack container also published `*:4318`. The native receiver on
`127.0.0.1:4318` still received the traffic, but a solo user with another service on 4318 will
see a confusing split.

## Doc citations

- https://code.claude.com/docs/en/monitoring-usage: "Claude Code ignores the OpenTelemetry exporter
  variables in a repository's `.claude/settings.json` and `.claude/settings.local.json`... Set them in
  managed settings, or have each developer set them in their shell or `~/.claude/settings.json`."
- https://code.claude.com/docs/en/monitoring-usage, variable table:
  "`CLAUDE_CODE_OTEL_HEADERS_HELPER_DEBOUNCE_MS` | Interval for refreshing dynamic headers
  (default: 1740000ms / 29 minutes)".
- https://code.claude.com/docs/en/settings: "A telemetry export variable in an `env` block doesn't take
  effect from project or local settings either, apart from a few off values."
- The `otelHeadersHelper` description was not read verbatim from the settings page. The behavior is
  proven by the runs above, and the 1,740,000 ms default was also read from the 2.1.337 binary.

## Consequences

- Stop condition not triggered: (a) and (b) pass, so `client setup` has a valid target and Task 8 onward
  may start.
- Task 13 must correct `docs/design.md:121` and `docs/operations.md:273`, which say these variables
  work from managed settings only. User-level settings work and the docs say so.
- Task 8 keeps its warning for a static `OTEL_EXPORTER_OTLP_HEADERS` in `env`. The helper won in the
  tested combination, but same-scope precedence was not tested.
- Task 6's rotate notice is right: a running session keeps the old token until it restarts or the
  refresh interval (default 29 min) passes. Docs and `doctor` should say "restart Claude Code after
  rotating".
- Check (c) found no hard failure, so `serve` need not be a hard prerequisite of `claude`. The quick start
  should still say to start `serve` first, because events sent during an outage are dropped.
