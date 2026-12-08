# Dwarpal

**Dwarpal** (द्वारपाल, Hindi: "gatekeeper") — learns what your AI coding agents actually need, then locks them to just that.

> **Status: alpha, under active development. Not for production use.**

## Why

Teams using Claude Code end up with one of two bad defaults:

- Developers click through permission prompts all day.
- Developers turn permissions off entirely.

Nobody knows which rules the team actually needs.

## What it does

Dwarpal is a self-hosted, single Go binary that turns your team's real Claude Code tool calls into least-privilege permission rules.

1. **See.** Claude Code sends tool-call telemetry over OpenTelemetry to Dwarpal. Before anything is stored, Dwarpal drops file contents, masks secrets and replaces developer identities with pseudonyms.
2. **Learn.** Dwarpal turns repeated, human-approved calls into candidate rules. It uses deterministic rules, not AI, and needs agreement from several developers. A built-in deny list always wins.
3. **Test.** Dwarpal replays the rules against recorded history before anything ships, and shows the prompts they remove and anything they would over-allow.
4. **Lock.** Dwarpal exports native Claude Code settings: a company managed-settings file and per-repo `.claude/settings.json` files. You review them in a normal pull request.

Dwarpal never enforces anything itself and installs nothing on laptops: Claude Code enforces the rules.

## Docs

- [Design](docs/design.md)
- [Architecture decisions](docs/adr/)
- [Glossary](docs/glossary.md)

## License

[Apache-2.0](LICENSE)
