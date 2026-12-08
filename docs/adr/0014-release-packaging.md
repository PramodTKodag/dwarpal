# 0014. Release packaging

- Status: accepted
- Date: 2026-12-08

## Decision

The repository root `Dockerfile` is created in week 1 and used everywhere: Docker Compose, CI end-to-end tests and release. The image is multi-stage, distroless static, non-root, with base images pinned by digest.

GoReleaser builds and publishes:

- Binaries for macOS, Linux and Windows.
- A Homebrew tap.

The release workflow builds the same Dockerfile with `docker/build-push-action` for multiple architectures, pushes it to GHCR, and attests the image digest.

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
