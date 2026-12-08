# Glossary

Use these terms exactly in code, docs, tests and commit messages.

| Term | Meaning |
|---|---|
| Tool call | One Claude Code tool invocation, stored as a single `toolcall.Call` built by joining its `tool_decision` and `tool_result` events on `tool_use_id` |
| Keep-list | The fixed set of fields Dwarpal stores. Everything else is dropped at ingest |
| Pseudonym (`user_key`) | `HMAC-SHA256(server_key, email)`. Counts distinct developers without storing who they are |
| Candidate | A generalized rule produced by learn before the gates are applied |
| Suggestion | A candidate that passed every gate, with its evidence attached |
| Suggestion set | All suggestions from one `dwarpal suggest` run. It is what replay tests and export writes |
| Gate | A learn check a candidate must pass: developer and call thresholds, zero rejects, no deny-list overlap, not human-removed |
| Company floor | Rules exported to the managed settings file. They apply to every repo |
| Repo layer | Rules exported to one repo's `.claude/settings.json` |
| Deny list | Built-in plus operator-added deny rules. Always exported, always wins |
| Over-broad | A proposed rule that would allow a call a human previously rejected. Blocks export |
| Newly blocked | A call previously accepted that the proposed rules would deny |
| Stale rule | An existing rule that matched zero calls in the window |
| Unverifiable | An existing `./`-anchored rule that replay cannot evaluate, because telemetry has no cwd |
| Unresolved | A tool call whose absolute path could not be mapped to a repo-relative path |
| Drift summary | What changed since the last export: new tools, rising ask counts, stale rules |
| Window | The history period learn and replay read (`window_days`) |
| Human-removed | A rule Dwarpal exported that is missing from the current files at the next export. It is never re-suggested |
| Core package | A pure package: no I/O, clock or randomness |
| Shell package | A package that performs effects: `config`, `store`, `ingest`, `jobs`, `cmd` |
