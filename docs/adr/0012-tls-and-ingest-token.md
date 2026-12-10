# 0012. Built-in TLS and write-only ingest token

- Status: accepted
- Date: 2026-12-08
- Amended by: [0019](0019-solo-onboarding.md)

## Context

The ingest token is distributed to every laptop through managed settings. If it leaked in clear text, an attacker could poison learning.

## Decision

- **TLS:**
  - Built in, minimum version 1.2, configured with certificate and key files.
  - Plain HTTP is accepted only on a loopback address. Any other address without TLS fails at startup.
- **Ingest token:**
  - 256-bit random value, write-only: it can submit telemetry and nothing else.
  - Stored only as a SHA-256 hash and compared in constant time.
  - Rotated with `dwarpal token rotate`.

## Consequences

- Secure by default, and local testing still works.
- A leaked token can only submit data, and learning safeguards limit its effect ([ADR 0008](0008-learning-safeguards.md)).

## Alternatives rejected

- **Always plain HTTP behind a proxy:** a misconfiguration silently exposes tokens.
- **Automatic Let's Encrypt:** internal hosts usually lack public DNS.
