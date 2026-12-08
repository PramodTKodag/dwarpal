# 0014. Release packaging

- Status: accepted
- Date: 2026-12-08

## Decision

GoReleaser builds and publishes:

- Binaries for macOS, Linux and Windows.
- A minimal Docker image.
- A Homebrew tap.

Every release includes:

- A syft SBOM.
- cosign signatures.
- GitHub artifact attestations.

## Consequences

- One-time setup cost of about a day.
- Users can verify provenance, which a security tool requires.

## Alternatives rejected

- **Binary only or Docker only:** friction for one of the two install paths.
- **A Helm chart:** maintenance burden with no users yet.
- **slsa-github-generator:** the project is archived.
