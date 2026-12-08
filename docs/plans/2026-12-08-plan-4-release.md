# Plan 4: Release Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship Dwarpal as signed, verifiable release artifacts:
- Binaries for macOS, Linux and Windows.
- A Homebrew cask.
- A multi-arch image built from the same root `Dockerfile` used everywhere else.

Add an operator guide with Docker Compose as the main install path, and a README whose quick start uses Compose. Then, only with the owner's explicit approval, make the repository public, protect `main`, and cut `v0.1.0`.

**Architecture:** One tag-triggered GitHub Actions workflow does two independent jobs in one run:

1. **Image.**
   - `docker/build-push-action` builds the root `Dockerfile` that Plan 1 owns, for `linux/amd64,linux/arm64`.
   - Build args `VERSION`, `COMMIT` and `DATE` feed the binary's ldflags.
   - `docker/metadata-action` supplies tags and OCI labels.
   - buildx attaches an SBOM and `mode=max` provenance.
   - The image is pushed to `ghcr.io/pramodtkodag/dwarpal:<version>` and `:latest`.
   - `actions/attest-build-provenance` then attests the pushed digest and pushes the attestation to the registry.
2. **Binaries.** GoReleaser v2:
   - Builds static `CGO_ENABLED=0 -trimpath` binaries, with the same metadata injected through `-ldflags`.
   - Archives them with `LICENSE` and `README.md`.
   - Writes `checksums.txt` and syft SBOMs.
   - Signs `checksums.txt` keylessly with `cosign sign-blob --bundle`.
   - Publishes the GitHub release and a Homebrew cask to `PramodTKodag/homebrew-tap`.
   - `actions/attest-build-provenance` then attests every file in `checksums.txt`.

GoReleaser does not touch Docker.

**Tech Stack:**
- GoReleaser v2.20.5
- cosign v3.1.6 (keyless, Sigstore bundle)
- syft v1.57.2
- Docker buildx with QEMU
- GitHub Actions, pinned by commit SHA
- `actions/attest-build-provenance` v4.2.2
- Docker Compose
- OpenSSL 3+ (for the docs' internal-CA commands)

**Spec:**
- [`../design.md`](../design.md) §11 "Stack" (Release) and §12 "Delivery plan" (week 4).
- [ADR 0014 Release packaging](../adr/0014-release-packaging.md).
- [ADR 0016 Apache-2.0 open core](../adr/0016-apache-2-open-core.md).
- [Shared contracts](2026-12-08-shared-contracts.md), which are binding. In particular:
  - "Docker (all plans)".
  - "`cmd/dwarpal`": version metadata, commands, exit codes.
  - "`internal/jobs`": `DiscoverRepos` reads `.git/config` directly, with no `git` binary.

---

## Global constraints

Copied from the [shared contracts](2026-12-08-shared-contracts.md#global-constraints-all-plans). If an executor finds a contract wrong, they stop and ask; they never silently diverge.

- **Module:** `github.com/PramodTKodag/dwarpal`
- **Go:** `go 1.26` in `go.mod`. Local toolchain is `go1.26.5`.
- **Dependencies:** pinned versions, exactly as listed in the contracts. Nothing else gets added without an ADR. This plan adds **no** Go module dependencies. GoReleaser, gitleaks and actionlint run only as tools.
- **No cgo.** Every build and test command in CI runs with `CGO_ENABLED=0`.
- **Lint:** golangci-lint v2 (`version: "2"` config). Local version is 2.15.0.
- **Logging:** `log/slog` only, JSON handler in `serve`. Never log commands, paths, tokens, emails or attribute values.
- **Errors:** wrap with `fmt.Errorf("<op>: %w", err)`.
- **Tests:** standard `testing` plus `go-cmp`. Table-driven.
- **Commits:** Conventional Commits (`feat:`, `test:`, `chore:`, `docs:`, `build:`, `ci:`). **No AI attribution**: no `Co-Authored-By`, `Assisted-by` or "Generated with" lines, in commits or in the PR body. The `commit-msg` hook from Plan 1 enforces this. Never use `--no-verify`.

**Docker (from the contracts, binding):**

- **One Dockerfile everywhere:** the root `Dockerfile` (Plan 1) is used for local runs, CI and release.
  - Multi-stage. The build stage is `golang:1.26`, pinned by digest, running `CGO_ENABLED=0 go build -trimpath`.
  - The runtime stage is `gcr.io/distroless/static-debian13:nonroot`, pinned by digest, as `USER nonroot` (65532).
  - The binary is `/dwarpal`, with `ENTRYPOINT ["/dwarpal"]` and `CMD ["serve"]`.
  - `ENV DWARPAL_CONFIG=/etc/dwarpal/dwarpal.yaml`, `EXPOSE 4318`, `VOLUME /var/lib/dwarpal`. The data dir is owned by nonroot, with mode 0700.
  - Build args `VERSION`, `COMMIT` and `DATE` feed the ldflags.
- **`compose.yaml`** (Plan 1) has one service, `dwarpal`:
  - Has both `image: ${DWARPAL_IMAGE:-ghcr.io/pramodtkodag/dwarpal:dev}` and `build: .`. Operators set `DWARPAL_IMAGE` to a release tag, then run `docker compose pull && docker compose up -d --no-build`. Contributors run `docker compose up --build`.
  - Runs `serve`; publishes `4318`.
  - Volumes: `dwarpal-data:/var/lib/dwarpal`, `./dwarpal.yaml:/etc/dwarpal/dwarpal.yaml:ro` and `./tls:/etc/dwarpal/tls:ro`.
  - Hardening: `read_only: true`, `cap_drop: [ALL]`, `no-new-privileges:true`, `restart: unless-stopped`.
  - Healthcheck: `["CMD", "/dwarpal", "healthcheck"]`.
- **Commands** run with `docker compose run --rm` against the same volume.
- **Health:**
  - `GET /healthz` needs no auth and returns 200 `ok` or 503.
  - `dwarpal healthcheck` checks the loopback form of `listen`. It trusts the configured cert file and uses its first DNS SAN, or `localhost`/`127.0.0.1` when present.
- **Export output:** each run writes `<out>/export-<YYYYMMDDTHHMMSSZ>/` containing `company/`, `repos/`, `diff.patch` and `report.md`. It goes through `<out>/.tmp-*` and a rename, so `<out>` can be a bind mount.
  - Per-repo files live at `repos/<host>/<owner>/<repo>/.claude/settings.json`.
  - On an empty store, export exits 2.
- **Export ownership:** folders are `0700` and files `0600`. On Linux, operators run `sudo install -d -o 65532 -g 65532 -m 0700 ./dwarpal-out` before an export and `sudo chown -R "$(id -u):$(id -g)" ./dwarpal-out/export-*` after it. Docker Desktop needs neither.
- **Manual health check:** `docker compose exec dwarpal /dwarpal healthcheck`, never `run --rm`.
- **No `.env` from the executor:** docs may tell operators to put `DWARPAL_IMAGE` in `.env`, but no plan step creates, reads or edits a `.env`.
- **Release:** Plan 4 builds and pushes this same Dockerfile with `docker/build-push-action` (multi-arch, SHA-pinned), then attests the digest. GoReleaser builds binaries only.

**Version metadata (from the contracts):**
- `cmd/dwarpal/version.go` (Plan 1) declares `var (version = "dev"; commit = ""; date = "")`.
- They are set with `-ldflags "-X main.version=… -X main.commit=… -X main.date=…"`. When unset, they fall back to `runtime/debug.ReadBuildInfo`.
- `dwarpal version` prints `dwarpal <version> (<commit>, <date>)`.
- Plan 4 feeds these consistently: GoReleaser sets the version (tag without `v`), the full commit SHA and the commit date (RFC 3339 UTC). The image build passes the same three values as build args.

**Plan 4 constraints:**

- **Git workflow:**
  - Work on branch `feat/plan-4-release` and make one commit per task.
  - Push the branch and open one PR against `main`.
  - Never push to `main`. Never merge.
- **Owner approvals:** never tag, never change repo or package visibility, never create the tap repo, and never delete Docker volumes without the owner's explicit approval, asked with `AskUserQuestion`. Each approval covers one scope only.
- **Secrets:**
  - Never read, write or print a secret or any `.env` file.
  - The owner enters the tap token themselves.
- **Pinning:**
  - Actions are pinned by full commit SHA, with a version comment.
  - Tool versions are exact.
  - Base-image digests are Plan 1's, and Dependabot keeps them current.

**Verified versions** (checked 2026-12-08 with `gh api repos/<repo>/releases/latest` and `gh api repos/<repo>/commits/<tag>`):

| Tool / action | Version | Commit SHA |
|---|---|---|
| `goreleaser/goreleaser` | v2.20.5 | `1ec3e871b52d9b0783d55e07d05f456a6b461755` |
| `goreleaser/goreleaser-action` | v7.3.0 | `a4f02ab5355a589de60d917a659ce617ed19b3de` |
| `actions/checkout` | v7.0.1 | `3d3c42e5aac5ba805825da76410c181273ba90b1` |
| `actions/setup-go` | v7.1.0 | `d8cbb8045d7f43706b9177cceb36c1f91a6644d5` |
| `sigstore/cosign-installer` | v4.1.4 (installs cosign v3.1.6) | `881c63bd87e38389154debd8331404ce7ca8a3ab` |
| `anchore/sbom-action/download-syft` | v0.24.4 (installs syft v1.57.2) | `dfcb83b97731532d72be422cbc51ee64adb6fd56` |
| `actions/attest-build-provenance` | v4.2.2 | `4d101475d8b20a2381f78447822ac1eab6504dd8` |
| `docker/setup-qemu-action` | v4.4.0 | `99012661954931238ded8c8b007157a8430204e1` |
| `docker/setup-buildx-action` | v4.4.1 | `f87e5991a6d7451dcb8d9637bfbc97413f497069` |
| `docker/login-action` | v4.8.0 | `8aa5831fb8d48d8f76594c7ddde61ae58019f550` |
| `docker/metadata-action` | v6.2.0 | `dc802804100637a589fabce1cb79ff13a1411302` |
| `docker/build-push-action` | v7.4.0 | `c3c9e263c25d99ce0380d002d59b67737d91b0dc` |
| gitleaks | v8.30.1 | n/a (`go run`) |
| actionlint | v1.7.12 | n/a (`go run`) |

**GoReleaser v2.20 facts this plan relies on:**
- Deprecated, so not used: `brews` (use `homebrew_casks`), `archives.builds` (use `ids`), `archives.format` and `format_overrides.format` (use `formats`), `homebrew_casks.binary` (use `binaries`), `snapshot.name_template` (use `version_template`).
- No `dockers`, `docker_manifests` or `dockers_v2` sections: the image is built by the workflow.
- The cask repository token is evaluated only when publishing, so snapshots don't need `HOMEBREW_TAP_GITHUB_TOKEN`.
- The `signs` pipe runs during snapshots, so local snapshots pass `--skip=sign`. Keyless cosign needs CI's OIDC token.

**Already checked locally (Docker Desktop on macOS):**
- A distroless `nonroot` container could read a bind-mounted key file with mode `0600` owned by the host user.
- On a Linux host, the key must be owned by uid 65532 instead. The docs say so.
- The internal-CA `openssl` commands in Task 3 produced a server cert that passes `openssl verify -CAfile ca.crt tls.crt` (OpenSSL 3+ syntax; `-noenc`).

## File structure

| Path | Action | Responsibility |
|---|---|---|
| `.goreleaser.yaml` | Create | Builds, archives, checksums, SBOMs, keyless signing, cask, changelog, release notes footer |
| `.github/dependabot.yml` | Modify only if needed | Make sure the `docker` ecosystem covers `/`, so the Dockerfile base digests stay current |
| `.github/workflows/release.yml` | Create | Tag-triggered image build and push, GoReleaser, attestations |
| `docs/operations.md` | Create | Operator guide, with Compose first |
| `README.md` | Modify | Install, Compose quick start, Verification; link to the operator guide |
| `.gitignore` | Modify only if needed | Ignore `/tls/` and `/tls-ca/` created by the quick start |

Plan 4 does **not** create or edit `Dockerfile`, `compose.yaml` or `cmd/dwarpal/version.go`; Plan 1 owns them. If any of them breaks the contract, stop and ask.

## Before you start

- [ ] **Step 0.1: Confirm Plans 1–3 are merged and branch off `main`**

```bash
cd /Users/thesilentknight/Projects/Personal/dwarpal
git switch main
git pull --ff-only
git status --short
ls Dockerfile compose.yaml cmd/dwarpal/version.go internal/export internal/jobs
git switch -c feat/plan-4-release
```

Expected:
- `git status --short` prints nothing.
- Every path listed exists.
- Git prints `Switched to a new branch 'feat/plan-4-release'`.

If anything is missing, stop: Plans 1–3 must be merged first.

- [ ] **Step 0.2: Confirm the Plan 1 pieces this plan builds on match the contract**

```bash
grep -nE '^ARG (VERSION|COMMIT|DATE)' Dockerfile
grep -nE '^(USER nonroot|EXPOSE 4318|VOLUME /var/lib/dwarpal|ENTRYPOINT \["/dwarpal"\]|CMD \["serve"\])' Dockerfile
grep -nE 'version += "dev"|commit += ""|date += ""' cmd/dwarpal/version.go
grep -nE 'DWARPAL_IMAGE|healthcheck|read_only|dwarpal-data|/etc/dwarpal/tls' compose.yaml
CGO_ENABLED=0 go build -trimpath \
  -ldflags "-X main.version=1.2.3 -X main.commit=abc123 -X main.date=2026-12-08T10:00:00Z" \
  -o /tmp/dwarpal-ldflags ./cmd/dwarpal && /tmp/dwarpal-ldflags version
```

Expected:
- Three `ARG` lines.
- Five runtime lines.
- Three var lines.
- Matches for all five compose patterns.
- Last line: `dwarpal 1.2.3 (abc123, 2026-12-08T10:00:00Z)`.

On any mismatch, stop and ask. Plan 4 never edits Plan 1's files to make them fit.

---

### Task 1: GoReleaser config (binaries, cask, signing) and Dependabot

**Files:**
- Create: `.goreleaser.yaml`
- Modify only if needed: `.github/dependabot.yml`

**Interfaces:**
- Consumes:
  - `./cmd/dwarpal`.
  - The ldflags targets `main.version`, `main.commit` and `main.date` (contract).
  - `LICENSE` and `README.md`.
- Produces, per tag `vX.Y.Z`:
  - `dwarpal_X.Y.Z_{darwin,linux}_{amd64,arm64}.tar.gz`
  - `dwarpal_X.Y.Z_windows_{amd64,arm64}.zip`
  - `<archive>.sbom.json` (SPDX)
  - `checksums.txt` and `checksums.txt.sigstore.json`
  - The cask `Casks/dwarpal.rb` in `PramodTKodag/homebrew-tap`
  - The GitHub release, with a verification footer
- Secrets read: `GITHUB_TOKEN`, and `HOMEBREW_TAP_GITHUB_TOKEN` (publish only).

- [ ] **Step 1.1: Install the pinned GoReleaser and check syft**

```bash
go install github.com/goreleaser/goreleaser/v2@v2.20.5
"$(go env GOPATH)/bin/goreleaser" --version | grep -E '^GitVersion'
syft version | grep -E '^Version'
```

Expected:
- `GitVersion:    2.20.5`
- `Version:       1.x.y`. If syft is missing: `brew install syft`.

- [ ] **Step 1.2: Create `.goreleaser.yaml`**

````yaml
# yaml-language-server: $schema=https://goreleaser.com/static/schema.json
# Release configuration (GoReleaser v2.20.5): binaries, archives, checksums,
# SBOMs, keyless signing and the Homebrew cask. The container image is built
# from the root Dockerfile by .github/workflows/release.yml, not here.
# Validate:  goreleaser check
# Dry run:   goreleaser release --snapshot --clean --skip=sign
version: 2

project_name: dwarpal

before:
  hooks:
    - go mod tidy -diff

builds:
  - id: dwarpal
    main: ./cmd/dwarpal
    binary: dwarpal
    env:
      - CGO_ENABLED=0
    flags:
      - -trimpath
    ldflags:
      - -s -w
      - -X main.version={{ .Version }}
      - -X main.commit={{ .FullCommit }}
      - -X main.date={{ .CommitDate }}
    mod_timestamp: "{{ .CommitTimestamp }}"
    goos:
      - darwin
      - linux
      - windows
    goarch:
      - amd64
      - arm64

archives:
  - id: dwarpal
    ids:
      - dwarpal
    formats:
      - tar.gz
    format_overrides:
      - goos: windows
        formats:
          - zip
    name_template: "{{ .ProjectName }}_{{ .Version }}_{{ .Os }}_{{ .Arch }}"
    files:
      - LICENSE
      - README.md

checksum:
  name_template: checksums.txt
  algorithm: sha256

sboms:
  - id: archives
    artifacts: archive

signs:
  - id: checksums-keyless
    cmd: cosign
    artifacts: checksum
    signature: "${artifact}.sigstore.json"
    args:
      - sign-blob
      - "--bundle=${signature}"
      - "${artifact}"
      - --yes
    output: true

homebrew_casks:
  - name: dwarpal
    ids:
      - dwarpal
    binaries:
      - dwarpal
    homepage: https://github.com/PramodTKodag/dwarpal
    description: Learns what your AI coding agents actually need, then locks them to just that.
    repository:
      owner: PramodTKodag
      name: homebrew-tap
      token: "{{ .Env.HOMEBREW_TAP_GITHUB_TOKEN }}"
    commit_msg_template: "chore(cask): dwarpal {{ .Tag }}"
    skip_upload: auto
    caveats: |
      dwarpal is not signed by Apple. If macOS blocks it, first verify the release:
        https://github.com/PramodTKodag/dwarpal/blob/main/docs/operations.md#verify-a-release
      Then clear the quarantine flag yourself:
        xattr -dr com.apple.quarantine "$(brew --caskroom)/dwarpal"

changelog:
  use: git
  sort: asc
  abbrev: 7
  filters:
    exclude:
      - '^test(\(.+\))?:'
      - '^ci(\(.+\))?:'
      - '^chore(\(.+\))?:'
  groups:
    - title: Features
      regexp: '^feat(\(.+\))?!?:.+$'
      order: 0
    - title: Bug fixes
      regexp: '^fix(\(.+\))?!?:.+$'
      order: 1
    - title: Performance
      regexp: '^perf(\(.+\))?!?:.+$'
      order: 2
    - title: Dependencies
      regexp: '^build\(deps\)!?:.+$'
      order: 3
    - title: Documentation
      regexp: '^docs(\(.+\))?!?:.+$'
      order: 4
    - title: Others
      order: 999

release:
  github:
    owner: PramodTKodag
    name: dwarpal
  prerelease: auto
  footer: |
    ## Container image

    `ghcr.io/pramodtkodag/dwarpal:{{ .Version }}` (linux/amd64, linux/arm64)

    ## Verify this release

    ```sh
    cosign verify-blob \
      --certificate-identity 'https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/{{ .Tag }}' \
      --certificate-oidc-issuer 'https://token.actions.githubusercontent.com' \
      --bundle checksums.txt.sigstore.json checksums.txt
    grep 'dwarpal_{{ .Version }}_linux_amd64.tar.gz$' checksums.txt | sha256sum -c -
    gh attestation verify dwarpal_{{ .Version }}_linux_amd64.tar.gz --repo PramodTKodag/dwarpal
    gh attestation verify oci://ghcr.io/pramodtkodag/dwarpal:{{ .Version }} --repo PramodTKodag/dwarpal
    ```

    Full guide: https://github.com/PramodTKodag/dwarpal/blob/main/docs/operations.md#verify-a-release

snapshot:
  version_template: "{{ incpatch .Version }}-next"
````

- [ ] **Step 1.3: Make sure Dependabot covers the Dockerfile base digests**

```bash
grep -nA2 'package-ecosystem: docker' .github/dependabot.yml
```

If it prints an entry with `directory: /`, leave the file unchanged; Plan 1 already added it. Otherwise, replace `.github/dependabot.yml` with:

```yaml
version: 2
updates:
  - package-ecosystem: gomod
    directory: /
    schedule:
      interval: weekly
    groups:
      go-minor-and-patch:
        update-types: ["minor", "patch"]
    commit-message:
      prefix: build
  - package-ecosystem: github-actions
    directory: /
    schedule:
      interval: weekly
    groups:
      actions:
        patterns: ["*"]
    commit-message:
      prefix: ci
  - package-ecosystem: docker
    directory: /
    schedule:
      interval: weekly
    commit-message:
      prefix: build
```

Before replacing it, diff against the current file. If Plan 1 added other entries, keep them, and add only the `docker` block.

- [ ] **Step 1.4: Validate the config**

```bash
"$(go env GOPATH)/bin/goreleaser" check
```

Expected:
- Exit 0, with output ending `1 configuration file(s) validated`.
- No `DEPRECATED` lines. Fix any named key; never silence a warning.

- [ ] **Step 1.5: Run a local snapshot release**

```bash
"$(go env GOPATH)/bin/goreleaser" release --snapshot --clean --skip=sign
```

`--clean` recreates the gitignored `dist/`. `--skip=sign` is needed because keyless cosign signing only works with CI's OIDC token.

Expected: exit 0, and the log ends `release succeeded`. Then inspect the output:

```bash
ls dist/*.tar.gz dist/*.zip dist/*.sbom.json dist/checksums.txt dist/homebrew/Casks/dwarpal.rb
SNAP="$(jq -r .version dist/metadata.json)"; echo "$SNAP"
tar -xzf "dist/dwarpal_${SNAP}_$(go env GOOS)_$(go env GOARCH).tar.gz" -C /tmp dwarpal LICENSE README.md
/tmp/dwarpal version
git log -1 --format='%H %cd' --date=format-local:%Y-%m-%dT%H:%M:%SZ
```

Run the last line with `TZ=UTC0` set.

Expected:
- 4 `.tar.gz` and 2 `.zip` archives, 6 `.sbom.json` files, `checksums.txt` and the cask.
- `SNAP` looks like `0.0.1-next`.
- `dwarpal 0.0.1-next (<40-hex SHA>, <date>)`, where the SHA and date equal the last line's output.

- [ ] **Step 1.6: Commit**

```bash
git add .goreleaser.yaml .github/dependabot.yml
git commit -m "build: add GoReleaser config for binaries, SBOMs, signing and cask"
```

If Step 1.3 left `dependabot.yml` unchanged, `git add` simply stages nothing for it.

---

### Task 2: Tag-triggered release workflow

**Files:**
- Create: `.github/workflows/release.yml`

**Interfaces:**
- Trigger: push of a tag matching `v*`.
- Job permissions: `contents: write`, `packages: write`, `id-token: write`, `attestations: write`. The workflow default is `permissions: {}`.
- Secrets: `GITHUB_TOKEN` (automatic) and `HOMEBREW_TAP_GITHUB_TOKEN` (Task 6).
- Image:
  - Built from the root `Dockerfile` for `linux/amd64,linux/arm64`.
  - Tags `ghcr.io/pramodtkodag/dwarpal:<version>` and `:latest`. `metadata-action` `latest=auto` skips `latest` for prerelease tags.
  - OCI labels: title, description, source, licenses (Apache-2.0), revision, created, version.
  - Build args `VERSION=<tag without v>`, `COMMIT=<full SHA>`, `DATE=<commit date, RFC 3339 UTC>`. These are the same values GoReleaser injects.
  - buildx SBOM and `provenance: mode=max`.
  - A GitHub attestation pushed to the registry.
- Binaries: GoReleaser (Task 1), then an attestation over `dist/checksums.txt`.
- Certificate identity for users: `https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/<tag>`.

**Design notes:**
- The image is pushed before GoReleaser creates the GitHub release, so a failed image build leaves no half-published release.
- `setup-go` caching is off, so a poisoned cache can't reach a release build.
- `persist-credentials: false`, because nothing pushes with git.
- `build-push-action` uses the checked-out path context (`context: .`), not a git context.

- [ ] **Step 2.1: Create `.github/workflows/release.yml`**

```yaml
name: release

on:
  push:
    tags:
      - "v*"

permissions: {}

concurrency:
  group: release-${{ github.ref }}
  cancel-in-progress: false

jobs:
  release:
    name: release
    runs-on: ubuntu-24.04
    timeout-minutes: 60
    permissions:
      contents: write # create the GitHub release and upload assets
      packages: write # push the image and its attestation to ghcr.io
      id-token: write # keyless cosign signing and attestations
      attestations: write # store artifact attestations
    steps:
      - name: Check out the tagged commit
        uses: actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1
        with:
          fetch-depth: 0
          persist-credentials: false

      - name: Set up Go
        uses: actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0
        with:
          go-version-file: go.mod
          cache: false

      - name: Run tests
        env:
          CGO_ENABLED: "0"
        run: go test ./...

      - name: Read commit date
        id: commit
        run: echo "date=$(TZ=UTC0 git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ)" >> "$GITHUB_OUTPUT"

      - name: Set up QEMU
        uses: docker/setup-qemu-action@99012661954931238ded8c8b007157a8430204e1 # v4.4.0

      - name: Set up Docker Buildx
        uses: docker/setup-buildx-action@f87e5991a6d7451dcb8d9637bfbc97413f497069 # v4.4.1

      - name: Log in to ghcr.io
        uses: docker/login-action@8aa5831fb8d48d8f76594c7ddde61ae58019f550 # v4.8.0
        with:
          registry: ghcr.io
          username: ${{ github.actor }}
          password: ${{ secrets.GITHUB_TOKEN }}

      - name: Image metadata
        id: meta
        uses: docker/metadata-action@dc802804100637a589fabce1cb79ff13a1411302 # v6.2.0
        with:
          images: ghcr.io/pramodtkodag/dwarpal
          tags: |
            type=semver,pattern={{version}}
          flavor: |
            latest=auto
          labels: |
            org.opencontainers.image.title=dwarpal
            org.opencontainers.image.description=Learns what your AI coding agents actually need, then locks them to just that.
            org.opencontainers.image.source=https://github.com/PramodTKodag/dwarpal
            org.opencontainers.image.licenses=Apache-2.0

      - name: Build and push image
        id: build
        uses: docker/build-push-action@c3c9e263c25d99ce0380d002d59b67737d91b0dc # v7.4.0
        with:
          context: .
          file: Dockerfile
          platforms: linux/amd64,linux/arm64
          push: true
          tags: ${{ steps.meta.outputs.tags }}
          labels: ${{ steps.meta.outputs.labels }}
          annotations: ${{ steps.meta.outputs.annotations }}
          build-args: |
            VERSION=${{ steps.meta.outputs.version }}
            COMMIT=${{ github.sha }}
            DATE=${{ steps.commit.outputs.date }}
          sbom: true
          provenance: mode=max

      - name: Check image digest
        env:
          DIGEST: ${{ steps.build.outputs.digest }}
        run: |
          if [[ ! "$DIGEST" =~ ^sha256:[0-9a-f]{64}$ ]]; then
            echo "::error::unexpected image digest: $DIGEST"
            exit 1
          fi

      - name: Attest image
        uses: actions/attest-build-provenance@4d101475d8b20a2381f78447822ac1eab6504dd8 # v4.2.2
        with:
          subject-name: ghcr.io/pramodtkodag/dwarpal
          subject-digest: ${{ steps.build.outputs.digest }}
          push-to-registry: true

      - name: Install cosign
        uses: sigstore/cosign-installer@881c63bd87e38389154debd8331404ce7ca8a3ab # v4.1.4
        with:
          cosign-release: v3.1.6

      - name: Install syft
        uses: anchore/sbom-action/download-syft@dfcb83b97731532d72be422cbc51ee64adb6fd56 # v0.24.4
        with:
          syft-version: v1.57.2

      - name: Run GoReleaser
        uses: goreleaser/goreleaser-action@a4f02ab5355a589de60d917a659ce617ed19b3de # v7.3.0
        with:
          distribution: goreleaser
          version: v2.20.5
          args: release --clean
        env:
          GITHUB_TOKEN: ${{ secrets.GITHUB_TOKEN }}
          HOMEBREW_TAP_GITHUB_TOKEN: ${{ secrets.HOMEBREW_TAP_GITHUB_TOKEN }}

      - name: Attest release archives and SBOMs
        uses: actions/attest-build-provenance@4d101475d8b20a2381f78447822ac1eab6504dd8 # v4.2.2
        with:
          subject-checksums: ./dist/checksums.txt
```

- [ ] **Step 2.2: Lint the workflow and check pinning**

```bash
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12 .github/workflows/release.yml
grep -nE 'uses: ' .github/workflows/release.yml | grep -vE '@[0-9a-f]{40} # v[0-9]+\.[0-9]+\.[0-9]+$'
```

Expected: no output from either command.

- [ ] **Step 2.3: Build the image locally with the workflow's build args**

This proves the root Dockerfile accepts the same args and stamps them into the binary. It builds the native architecture and loads it, then builds the other architecture.

```bash
COMMIT="$(git rev-parse HEAD)"
DATE="$(TZ=UTC0 git log -1 --format=%cd --date=format-local:%Y-%m-%dT%H:%M:%SZ)"
NATIVE="linux/$(go env GOARCH)"
OTHER="$([ "$(go env GOARCH)" = arm64 ] && echo linux/amd64 || echo linux/arm64)"
docker buildx build --platform "$NATIVE" --load \
  --build-arg VERSION=0.0.0-release-check --build-arg COMMIT="$COMMIT" --build-arg DATE="$DATE" \
  -t dwarpal-release-check:native .
docker run --rm dwarpal-release-check:native version
docker buildx build --platform "$OTHER" --load \
  --build-arg VERSION=0.0.0-release-check --build-arg COMMIT="$COMMIT" --build-arg DATE="$DATE" \
  -t dwarpal-release-check:other .
docker image inspect dwarpal-release-check:other --format '{{.Os}}/{{.Architecture}}'
```

Expected:
- Both builds succeed.
- `dwarpal 0.0.0-release-check (<COMMIT>, <DATE>)`, with the same values as the shell variables.
- `$OTHER` printed back, for example `linux/amd64`.

The two local tags are left in place; mention them in the PR report.

- [ ] **Step 2.4: Commit**

```bash
git add .github/workflows/release.yml
git commit -m "ci: add tag-triggered release workflow for image, binaries and attestations"
```

---

### Task 3: Operator guide (Compose first)

**Files:**
- Create: `docs/operations.md`

**Interfaces:**
- Consumes:
  - Plan 1's `compose.yaml` and `Dockerfile` facts (contract).
  - CLI commands, flags and exit codes.
  - `config.Config` keys.
  - Managed-settings paths and the telemetry env (design §6).
  - Export output `<out>/export-<YYYYMMDDTHHMMSSZ>/` (contract).
- Produces the anchors `#verify-a-release` (linked from the cask caveats, the release footer and the README) and `#design-partner-onboarding-checklist`.

- [ ] **Step 3.1: Create `docs/operations.md`**

````markdown
# Operating Dwarpal

This guide is for the platform lead who runs Dwarpal for a team. It covers installing with Docker Compose (or natively), TLS, the ingest token, turning on telemetry on laptops, onboarding a design-partner team, and backup, upgrade, retention and release verification.

## How it fits together

- One `dwarpal serve` container receives Claude Code telemetry over OTLP/HTTP on port 4318, at `POST /v1/logs`.
- Laptops send it because a managed-settings file, shipped through MDM, turns telemetry on and points it at the server.
- You run `suggest`, `replay` and `export` as one-off containers against the same data volume.
- Dwarpal makes no outbound network calls and installs nothing on laptops.

## Install with Docker Compose (recommended)

You need Docker Engine with the Compose plugin on a Linux host.

### 1. Get `compose.yaml` at the release you're installing

```sh
sudo git clone --depth 1 --branch v0.1.0 https://github.com/PramodTKodag/dwarpal /opt/dwarpal
cd /opt/dwarpal
```

### 2. Use the published, verified image

Verify the image first (see [Verify a release](#verify-a-release)):

```sh
gh attestation verify oci://ghcr.io/pramodtkodag/dwarpal:0.1.0 --repo PramodTKodag/dwarpal
```

`compose.yaml` reads the image name from `DWARPAL_IMAGE`. Set it once in a `.env` file next to `compose.yaml`; Compose loads that file on every command, so `run`, `up` and `pull` all use the same image. The file holds no secret.

```sh
printf 'DWARPAL_IMAGE=ghcr.io/pramodtkodag/dwarpal:0.1.0\n' | sudo tee .env
sudo docker compose pull
```

You can instead set it for one command at a time, for example `DWARPAL_IMAGE=ghcr.io/pramodtkodag/dwarpal:0.1.0 docker compose pull`. But every later command then needs it too. Without it, Compose falls back to the `:dev` tag, which is not published.

### 3. TLS certificate

Plain HTTP is allowed only on a loopback address. A container must be reachable from laptops, so it must use TLS. Put the certificate and key in `./tls/`; Compose mounts that folder read-only at `/etc/dwarpal/tls`. See [TLS certificates](#tls-certificates).

### 4. Configure

Create `dwarpal.yaml` next to `compose.yaml`. Unknown keys and invalid values stop startup with a clear message.

```yaml
listen: ":4318"
public_url: https://dwarpal.example.internal:4318   # the URL laptops send to; export needs it
tls:
  cert_file: /etc/dwarpal/tls/tls.crt
  key_file: /etc/dwarpal/tls/tls.key
data_dir: /var/lib/dwarpal
retention_days: 90
learn:
  window_days: 30
  min_developers: 3
  min_calls: 10
  min_files_for_dir_glob: 5
  company_floor_min_repos: 3
```

- `data_dir` is the `dwarpal-data` volume. Dwarpal keeps `events.db` and `state.db` there with modes `0700`/`0600`, and refuses to start if they are group- or world-accessible.
- `learn` thresholds decide when a repeated, human-approved call becomes a candidate rule. Keep `min_developers` at 3 or more for a real team: one developer alone should not be able to shape a team rule.
- To add your own deny rules, set `deny_list.extra_file` to a file under `/etc/dwarpal/tls/`, the only extra folder the container can read. Deny rules always win.

### 5. Create the ingest token, then start

```sh
sudo docker compose run --rm -T dwarpal token create   # printed once: store it in your password manager
sudo docker compose up -d --no-build
sudo docker compose ps                                  # STATUS shows "(healthy)" after a few seconds
sudo docker compose exec dwarpal /dwarpal healthcheck   # exit 0 means healthy
sudo docker compose logs -f dwarpal
```

The container runs as uid 65532 with a read-only root filesystem, no Linux capabilities and `no-new-privileges`. Its healthcheck runs `/dwarpal healthcheck`, which calls `GET /healthz` over loopback TLS. Run it by hand with `exec`, never `run --rm`: a one-off container has its own loopback, where nothing is listening.

### Every command, through Compose

Each command except the health check runs as a one-off container on the same volume. `serve` keeps running meanwhile; analysis jobs take a lock (`<data_dir>/jobs.lock`), so they never run in parallel.

| Task | Command |
|---|---|
| Version | `docker compose run --rm dwarpal version` |
| Health (inside the running service) | `docker compose exec dwarpal /dwarpal healthcheck` |
| Create the token | `docker compose run --rm -T dwarpal token create` |
| Rotate the token | `docker compose run --rm -T dwarpal token rotate` |
| Learn candidate rules | `docker compose run --rm dwarpal suggest` |
| Test them | `docker compose run --rm dwarpal replay` (add `--format json` for JSON) |
| Export | see below |

Export reads your repo checkouts and writes to a folder on the host. The output is private: folders are `0700` and files `0600`, because the company file can hold the ingest token. On a Linux host the container writes as uid 65532, so give it the folder first, then take the new export back:

```sh
# Linux only: let the container user (uid 65532) write the output folder.
sudo install -d -o 65532 -g 65532 -m 0700 ./dwarpal-out

sudo docker compose run --rm \
  -v /srv/checkouts:/repos:ro \
  -v ./dwarpal-out:/out \
  dwarpal export --repos /repos --out /out

# Linux only: make the export yours so you can read and commit it.
sudo chown -R "$(id -u):$(id -g)" ./dwarpal-out/export-*
```

Docker Desktop on macOS and Windows needs neither Linux step; there, a plain `mkdir -p dwarpal-out` is enough.

- `--repos` is a directory whose immediate children are git checkouts. Dwarpal matches each one to telemetry by the `origin` URL in its `.git/config`. It reads the file directly, so no `git` is needed in the image.
- Each run writes a new folder, `dwarpal-out/export-<YYYYMMDDTHHMMSSZ>/`:

  ```
  export-20261208T101500Z/
    company/managed-settings.json
    repos/<host>/<owner>/<repo>/.claude/settings.json
    diff.patch
    report.md
  ```

  Earlier runs stay as they are. A run that fails leaves only a `.tmp-*` folder behind, never a partial export.
- To put the ingest token into the company file, mount it read-only and pass `--ingest-token-file`:

  ```sh
  sudo docker compose run --rm -v /srv/checkouts:/repos:ro -v ./dwarpal-out:/out \
    -v /root/dwarpal-ingest.token:/run/dwarpal/ingest.token:ro \
    dwarpal export --repos /repos --out /out --ingest-token-file /run/dwarpal/ingest.token
  ```

- Exit codes:
  - 0: ok.
  - 1: error.
  - 2: replay did not pass, or over-broad rules were found. `export` refuses to run until the latest replay passes; on a fresh install, with no suggestions yet, it also exits 2.
- Ship the output by hand:
  - Each `repos/<host>/<owner>/<repo>/.claude/settings.json` (for example `repos/github.com/acme/api/…`) goes in a PR to that repo.
  - `company/managed-settings.json` goes through MDM.
  - Read `report.md` first.

## Install without Docker

Every release is signed and attested; verify before installing.

- **Homebrew (macOS, Linux):** `brew install --cask pramodtkodag/tap/dwarpal`. The macOS binary is not signed by Apple. If macOS blocks it, verify the release, then run `xattr -dr com.apple.quarantine "$(brew --caskroom)/dwarpal"`.
- **Release archive:**
  - Download `dwarpal_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows), plus `checksums.txt` and `checksums.txt.sigstore.json`, from the [releases page](https://github.com/PramodTKodag/dwarpal/releases).
  - Verify them.
  - Then: `tar -xzf dwarpal_<version>_linux_amd64.tar.gz dwarpal && sudo install -m 0755 dwarpal /usr/local/bin/dwarpal`.
- **From source (Go 1.26+):** `CGO_ENABLED=0 go install github.com/PramodTKodag/dwarpal/cmd/dwarpal@latest`.

A minimal systemd unit for the native binary (`/etc/systemd/system/dwarpal.service`). Create the user first with `sudo useradd --system --no-create-home --shell /usr/sbin/nologin dwarpal`.

```ini
[Unit]
Description=Dwarpal telemetry receiver
After=network-online.target
Wants=network-online.target

[Service]
User=dwarpal
Group=dwarpal
Environment=DWARPAL_CONFIG=/etc/dwarpal/dwarpal.yaml
ExecStart=/usr/local/bin/dwarpal serve
StateDirectory=dwarpal
StateDirectoryMode=0700
Restart=on-failure
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes

[Install]
WantedBy=multi-user.target
```

Run every other command as that user: `sudo -u dwarpal dwarpal <command> --config /etc/dwarpal/dwarpal.yaml`.

## TLS certificates

Dwarpal serves TLS itself, with TLS 1.2 or later. Plain HTTP is allowed only when `listen` is a loopback address (`127.0.0.1`, `::1` or `localhost`); otherwise startup fails. A container is never reachable on loopback from laptops, so a containerized Dwarpal always needs TLS.

**Prefer your company's internal CA.**
- Ask it for a server certificate whose subject alternative names include:
  - The host in `public_url`.
  - `localhost`, which the container healthcheck uses.
- Laptops already trust that CA, so nothing else changes. Claude Code trusts the operating system's certificate store.

**If you have no internal CA**, create a small one for Dwarpal with OpenSSL 3 or later. Keep the CA key out of `./tls/` and off the server once you're done.

```sh
mkdir -p ~/dwarpal-ca && cd ~/dwarpal-ca

# 1. The CA (valid 5 years). Guard ca.key: whoever holds it can impersonate any host to laptops that trust ca.crt.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -days 1825 \
  -keyout ca.key -out ca.crt -subj "/CN=Dwarpal internal CA" \
  -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign,cRLSign"

# 2. The server key and signing request.
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc \
  -keyout tls.key -out tls.csr -subj "/CN=dwarpal.example.internal"

# 3. Sign it for about 13 months, naming the public host and localhost.
printf '%s\n' \
  'basicConstraints=critical,CA:FALSE' \
  'keyUsage=critical,digitalSignature' \
  'extendedKeyUsage=serverAuth' \
  'subjectAltName=DNS:dwarpal.example.internal,DNS:localhost,IP:127.0.0.1' > server.ext
openssl x509 -req -in tls.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 397 \
  -extfile server.ext -out tls.crt
openssl verify -CAfile ca.crt tls.crt   # prints "tls.crt: OK"
```

Copy only `tls.crt` and `tls.key` to `/opt/dwarpal/tls/`. The key must be readable by the container user:

```sh
sudo install -m 0644 tls.crt /opt/dwarpal/tls/tls.crt
sudo install -m 0600 -o 65532 -g 65532 tls.key /opt/dwarpal/tls/tls.key
```

Ship `ca.crt` to laptops through MDM, into the system trust store. To test on a single machine instead, start Claude Code with `NODE_EXTRA_CA_CERTS=/path/to/ca.crt`. Never turn certificate checks off.

To renew, replace both files, then run `docker compose restart dwarpal`.

## Ingest token

Laptops authenticate with one write-only bearer token. It can submit telemetry and nothing else. Dwarpal stores only its SHA-256 hash.

- `token create` prints the token (`dwp_…`) once, and fails if a token already exists.
- `token rotate` replaces it. The old token stops working at once, so update the managed-settings file right after rotating. Telemetry from laptops still on the old token is rejected (401) until they get the new file.

## Turn on telemetry on laptops

Claude Code reads exporter, endpoint and header settings only from managed settings, never from project settings. Ship this file through MDM to a pilot group first:

```json
{
  "env": {
    "CLAUDE_CODE_ENABLE_TELEMETRY": "1",
    "OTEL_LOGS_EXPORTER": "otlp",
    "OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf",
    "OTEL_EXPORTER_OTLP_ENDPOINT": "https://dwarpal.example.internal:4318",
    "OTEL_EXPORTER_OTLP_HEADERS": "Authorization=Bearer <ingest token>",
    "OTEL_LOG_TOOL_DETAILS": "1",
    "OTEL_METRICS_INCLUDE_REPOSITORY": "true"
  }
}
```

- `OTEL_EXPORTER_OTLP_ENDPOINT` is your `public_url`. Claude Code appends `/v1/logs`.
- `OTEL_LOG_TOOL_DETAILS=1` sends tool inputs. Dwarpal drops file contents and masks secrets before storing anything.
- `OTEL_METRICS_INCLUDE_REPOSITORY=true` tags each call with its repo, taken from the `origin` remote.
- If you already ship a managed-settings file, add these `env` keys to it; there is only one file per machine.
- Later, `export` writes a full `company/managed-settings.json`. It holds this telemetry block, the header too with `--ingest-token-file`, plus floor rules and the deny list. It replaces this snippet.

**MDM paths:**

| OS | Path |
|---|---|
| macOS | `/Library/Application Support/ClaudeCode/managed-settings.json` |
| Linux | `/etc/claude-code/managed-settings.json` |
| Windows | `C:\Program Files\ClaudeCode\managed-settings.json` |

Server-managed settings outrank file and MDM managed settings. Where your organization uses server-managed settings, this file is ignored.

## Design-partner onboarding checklist

Before:

- [ ] Walk the team lead through what is stored and what is dropped ([design §3](design.md#3-ingest-and-data-model)). Agree on `retention_days`.
- [ ] Confirm the organization doesn't use server-managed settings for Claude Code. They would override the MDM file.
- [ ] Pick a pilot group of at least `min_developers` (3) developers who work in the same repos.
- [ ] Confirm those repos have an `origin` remote, which is how calls are tied to repos.

Setup:

- [ ] Get a server certificate from the internal CA, or follow [TLS certificates](#tls-certificates).
- [ ] Install with Compose, run `token create`, start the service, and check `docker compose ps` shows `(healthy)`.
- [ ] Ship the telemetry snippet through MDM to the pilot group only.
- [ ] Within a day, check `docker compose logs dwarpal`. Ingest requests should succeed. 401 means a wrong or missing token header. TLS errors on laptops mean they don't trust the certificate.

After one to two weeks:

- [ ] Run `suggest` and `replay`, and review the report with the team lead.
- [ ] Check out the team's repos on the server host, then run `export`.
- [ ] Open one PR per repo with the exported `.claude/settings.json`; the team reviews and merges.
- [ ] Ship `company/managed-settings.json` through MDM.
- [ ] One week later, run `replay` again and record the drop in permission pop-ups.

Offboarding:

- [ ] Remove the telemetry `env` keys from the MDM file.
- [ ] If the team asks, stop the service and delete the data volume. This cannot be undone.

## Backup and restore

The `dwarpal-data` volume is the whole state:
- `events.db`: tool calls.
- `state.db`: token hash, HMAC key, suggestions, replays and export history.

Treat backups as secrets. The HMAC key is what keeps developer pseudonyms unlinkable.

Back up with the service stopped, so the SQLite files and their WAL are consistent. On a Linux host, the volume is a plain directory:

```sh
cd /opt/dwarpal
VOLUME_DIR="$(sudo docker volume inspect --format '{{ .Mountpoint }}' "$(basename "$PWD")_dwarpal-data")"
sudo docker compose stop dwarpal
sudo tar -C "$VOLUME_DIR" -czpf "/var/backups/dwarpal-$(date +%F).tar.gz" .
sudo docker compose start dwarpal
```

`-p` keeps uid 65532 and the `0700`/`0600` modes, which Dwarpal checks at startup.

To restore, set aside the current data instead of deleting it, then unpack the backup:

```sh
sudo docker compose stop dwarpal
sudo mv "$VOLUME_DIR" "$VOLUME_DIR.before-restore-$(date +%s)"
sudo install -d -o 65532 -g 65532 -m 0700 "$VOLUME_DIR"
sudo tar -C "$VOLUME_DIR" -xzpf /var/backups/dwarpal-YYYY-MM-DD.tar.gz --same-owner
sudo docker compose start dwarpal
```

## Upgrade

1. Read the release notes, and verify the new release ([below](#verify-a-release)).
2. Back up the data volume.
3. Fetch the new tag's `compose.yaml`:

   ```sh
   sudo git -C /opt/dwarpal fetch --depth 1 origin tag vX.Y.Z
   sudo git -C /opt/dwarpal checkout vX.Y.Z
   ```

4. Point `DWARPAL_IMAGE` at the new release: `printf 'DWARPAL_IMAGE=ghcr.io/pramodtkodag/dwarpal:X.Y.Z\n' | sudo tee .env`.
5. Run `sudo docker compose pull && sudo docker compose up -d --no-build`. Database migrations run at startup.
6. Run `sudo docker compose run --rm dwarpal version`, `sudo docker compose ps` and `sudo docker compose exec dwarpal /dwarpal healthcheck`. The service should be `(healthy)`, and the health check should exit 0.

Migrations are forward-only. To roll back, restore the backup taken before the upgrade and run the old tag.

## Retention

- A daily job in `serve` deletes tool-call rows older than `retention_days` (default 90, minimum 1).
- Keep `retention_days` at or above `learn.window_days`, or learning sees less history than the window asks for.
- Retention applies to `events.db`. `state.db` keeps suggestion, replay and export history for drift detection.
- SQLite reuses freed space, so the database file doesn't shrink after deletes; it stops growing once retention is in steady state.
- Old `export-*` folders are yours to keep or delete.

## Verify a release

Each release is built by `.github/workflows/release.yml` from a `v*` tag, and ships:

- `checksums.txt`, signed keylessly with cosign: `checksums.txt.sigstore.json`.
- A syft SBOM per archive (`*.sbom.json`).
- GitHub artifact attestations for every file in `checksums.txt`.
- An image whose digest is attested in GitHub. buildx also attaches an SBOM and provenance to it.

```sh
VERSION=0.1.0
gh release download "v$VERSION" --repo PramodTKodag/dwarpal \
  --pattern 'checksums.txt*' --pattern "dwarpal_${VERSION}_linux_amd64.tar.gz"

# 1. The checksum file was signed by this repo's release workflow for this tag.
cosign verify-blob \
  --certificate-identity "https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/v$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --bundle checksums.txt.sigstore.json checksums.txt

# 2. The archive matches the signed checksum (macOS: shasum -a 256 -c -).
grep "dwarpal_${VERSION}_linux_amd64.tar.gz\$" checksums.txt | sha256sum -c -

# 3. GitHub attests the archive was built by this repo's workflow.
gh attestation verify "dwarpal_${VERSION}_linux_amd64.tar.gz" --repo PramodTKodag/dwarpal

# 4. Same for the container image.
gh attestation verify "oci://ghcr.io/pramodtkodag/dwarpal:$VERSION" --repo PramodTKodag/dwarpal
```

Expected:
1. `Verified OK`.
2. `dwarpal_<version>_linux_amd64.tar.gz: OK`.
3–4. `✓ Verification succeeded!`.

Stop if any check fails.
````

- [ ] **Step 3.2: Check the anchors**

```bash
grep -nE '^## (Verify a release|Design-partner onboarding checklist|TLS certificates)$' docs/operations.md
grep -n '^## 3. Ingest and data model' docs/design.md
```

Expected: three matches in `operations.md` and one in `design.md`.

- [ ] **Step 3.3: Exercise the Compose path end to end in a throwaway clone**

This runs the guide's own steps against a locally built image tagged like the published one: TLS, `DWARPAL_IMAGE`, token, health and commands. Nothing is pushed.
- `DWARPAL_IMAGE` is set in the shell. This step never creates or edits a `.env` file.
- `docker compose pull` is skipped because the tag exists only locally.

```bash
CHECK="$(mktemp -d)"
git clone --quiet --depth 1 "file://$PWD" "$CHECK/dwarpal"
docker tag dwarpal-release-check:native ghcr.io/pramodtkodag/dwarpal:0.0.0-docs-check
cd "$CHECK/dwarpal"
export COMPOSE_PROJECT_NAME=dwarpal-docs-check
export DWARPAL_IMAGE=ghcr.io/pramodtkodag/dwarpal:0.0.0-docs-check

mkdir -p "$CHECK/ca" tls && (
  cd "$CHECK/ca"
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -days 2 \
    -keyout ca.key -out ca.crt -subj "/CN=Dwarpal docs check CA" \
    -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign,cRLSign"
  openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc \
    -keyout tls.key -out tls.csr -subj "/CN=localhost"
  printf '%s\n' 'basicConstraints=critical,CA:FALSE' 'keyUsage=critical,digitalSignature' \
    'extendedKeyUsage=serverAuth' 'subjectAltName=DNS:localhost,IP:127.0.0.1' > server.ext
  openssl x509 -req -in tls.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 2 -extfile server.ext -out tls.crt
  openssl verify -CAfile ca.crt tls.crt
)
cp "$CHECK/ca/tls.crt" "$CHECK/ca/tls.key" tls/

printf '%s\n' 'listen: ":4318"' 'public_url: https://localhost:4318' 'tls:' \
  '  cert_file: /etc/dwarpal/tls/tls.crt' '  key_file: /etc/dwarpal/tls/tls.key' \
  'data_dir: /var/lib/dwarpal' > dwarpal.yaml

docker compose config --format json | jq -r '.services.dwarpal.image'
docker compose run --rm -T dwarpal token create | grep -cE '^dwp_'
docker compose up -d --no-build
sleep 20
docker compose ps --format '{{.Service}} {{.Status}}'
curl -fsS --cacert "$CHECK/ca/ca.crt" https://localhost:4318/healthz; echo
docker compose run --rm dwarpal version
docker compose exec dwarpal /dwarpal healthcheck; echo "healthcheck exit=$?"
mkdir -p dwarpal-out "$CHECK/empty-repos"
docker compose run --rm -v "$CHECK/empty-repos:/repos:ro" -v ./dwarpal-out:/out dwarpal export --repos /repos --out /out; echo "export exit=$?"
docker compose down
cd /Users/thesilentknight/Projects/Personal/dwarpal
```

Expected, in order:
1. `tls.crt: OK`.
2. `ghcr.io/pramodtkodag/dwarpal:0.0.0-docs-check`: `DWARPAL_IMAGE` took effect.
3. `1`: the token was created; it is not printed.
4. `dwarpal Up … (healthy)`.
5. `ok`.
6. `dwarpal 0.0.0-release-check (<COMMIT>, <DATE>)`.
7. `healthcheck exit=0`.
8. `export exit=2`: an empty store has no suggestion set, so export refuses, as documented. Any other code means the docs are wrong; stop and ask.
9. `docker compose down` stops and removes the containers and network.

The named volume `dwarpal-docs-check_dwarpal-data` is kept on purpose. Deleting it needs the owner's approval; list it in the PR report.

Not exercised here: the backup and restore commands. They read the volume's host directory, which exists only on a Linux Docker host, not under Docker Desktop. Say so in the PR body.

- [ ] **Step 3.4: Commit**

```bash
git add docs/operations.md
git commit -m "docs: add operator guide with Docker Compose install"
```

---

### Task 4: README install, Compose quick start and verification

**Files:**
- Modify: `README.md`
- Modify only if needed: `.gitignore`

**Interfaces:**
- Keep the tagline line exactly: `**Dwarpal** (द्वारपाल, Hindi: "gatekeeper") — learns what your AI coding agents actually need, then locks them to just that.`
- Keep every existing section unchanged.
- Add Install, Quick start (Compose first, native loopback second) and Verification after "What it does". Add the operator guide to Docs.

- [ ] **Step 4.1: Replace `README.md`**

````markdown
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

## Install

**Docker Compose** (recommended): clone this repo and use its `compose.yaml`; see the [quick start](#quick-start) and the [operator guide](docs/operations.md#install-with-docker-compose-recommended). The image is `ghcr.io/pramodtkodag/dwarpal` (linux/amd64, linux/arm64).

**Homebrew** (macOS, Linux):

```sh
brew install --cask pramodtkodag/tap/dwarpal
```

**Release archives** for macOS, Linux and Windows (amd64, arm64) are on the [releases page](https://github.com/PramodTKodag/dwarpal/releases). Verify them first (see [Verification](#verification)).

**From source** (Go 1.26+):

```sh
CGO_ENABLED=0 go install github.com/PramodTKodag/dwarpal/cmd/dwarpal@latest
```

## Quick start

### With Docker Compose

Try it alone on your machine. A container is only reachable over TLS, so the first step makes a throwaway local CA and a `localhost` certificate (OpenSSL 3+). The low `learn` thresholds let one developer produce rules; a real team keeps the defaults.

```sh
git clone https://github.com/PramodTKodag/dwarpal && cd dwarpal

mkdir -p tls-ca tls
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -days 30 \
  -keyout tls-ca/ca.key -out tls-ca/ca.crt -subj "/CN=Dwarpal demo CA" \
  -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign,cRLSign"
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc \
  -keyout tls/tls.key -out tls-ca/tls.csr -subj "/CN=localhost"
printf '%s\n' 'basicConstraints=critical,CA:FALSE' 'keyUsage=critical,digitalSignature' \
  'extendedKeyUsage=serverAuth' 'subjectAltName=DNS:localhost,IP:127.0.0.1' > tls-ca/server.ext
openssl x509 -req -in tls-ca/tls.csr -CA tls-ca/ca.crt -CAkey tls-ca/ca.key -CAcreateserial \
  -days 30 -extfile tls-ca/server.ext -out tls/tls.crt
# Linux only: the container user (uid 65532) must be able to read the key.
# sudo chown 65532:65532 tls/tls.key

cat > dwarpal.yaml <<'EOF'
listen: ":4318"
public_url: https://localhost:4318
tls:
  cert_file: /etc/dwarpal/tls/tls.crt
  key_file: /etc/dwarpal/tls/tls.key
data_dir: /var/lib/dwarpal
learn:
  min_developers: 1
  min_calls: 3
EOF

export DWARPAL_IMAGE=ghcr.io/pramodtkodag/dwarpal:0.1.0   # the release to run
docker compose pull
export DWARPAL_TOKEN="$(docker compose run --rm -T dwarpal token create)"   # printed once; keep it
docker compose up -d --no-build
docker compose ps                                  # wait for "(healthy)"
docker compose exec dwarpal /dwarpal healthcheck   # exit 0 means healthy
```

To build the image from your checkout instead, skip `DWARPAL_IMAGE` and `pull`, and run `docker compose up -d --build`.

In a second terminal, in the same folder, start Claude Code with telemetry pointed at Dwarpal. Work as usual for a while:

```sh
export NODE_EXTRA_CA_CERTS="$PWD/tls-ca/ca.crt"   # trust the demo CA
export CLAUDE_CODE_ENABLE_TELEMETRY=1
export OTEL_LOGS_EXPORTER=otlp
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
export OTEL_EXPORTER_OTLP_ENDPOINT=https://localhost:4318
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer $DWARPAL_TOKEN"   # same token as the first terminal
export OTEL_LOG_TOOL_DETAILS=1
export OTEL_METRICS_INCLUDE_REPOSITORY=true
claude
```

Then, back in the first terminal, learn, test and export:

```sh
docker compose run --rm dwarpal suggest    # candidate rules and drift since the last export
docker compose run --rm dwarpal replay     # test them against your history; exit 2 means over-broad
mkdir -p dwarpal-out                       # Linux: sudo install -d -o 65532 -g 65532 -m 0700 ./dwarpal-out
docker compose run --rm -v ~/code:/repos:ro -v ./dwarpal-out:/out \
  dwarpal export --repos /repos --out /out # writes dwarpal-out/export-<timestamp>/ for you to review
# Linux: sudo chown -R "$(id -u):$(id -g)" ./dwarpal-out/export-*
```

The export is private (folders `0700`, files `0600`). Docker Desktop on macOS and Windows needs neither Linux step.

### Without Docker

On loopback, Dwarpal allows plain HTTP, so the native binary needs no certificate:

```sh
mkdir dwarpal-demo && cd dwarpal-demo
printf '%s\n' 'listen: "127.0.0.1:4318"' 'public_url: http://127.0.0.1:4318' 'data_dir: ./dwarpal-data' \
  'learn:' '  min_developers: 1' '  min_calls: 3' > dwarpal.yaml
export DWARPAL_TOKEN="$(dwarpal token create)"
dwarpal serve
```

Point Claude Code at `http://127.0.0.1:4318` with the same variables as above, minus `NODE_EXTRA_CA_CERTS`. Then run `dwarpal suggest`, `dwarpal replay` and `dwarpal export --repos ~/code`.

To run Dwarpal for a team, with an internal CA, MDM-managed settings and a design-partner checklist, see the [operator guide](docs/operations.md).

## Verification

Every release is built by GitHub Actions from a `v*` tag:
- Its checksum file is signed with cosign (keyless).
- Each archive has a syft SBOM.
- GitHub attests both the archives and the image.

```sh
VERSION=0.1.0
cosign verify-blob \
  --certificate-identity "https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/v$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --bundle checksums.txt.sigstore.json checksums.txt
gh attestation verify "dwarpal_${VERSION}_linux_amd64.tar.gz" --repo PramodTKodag/dwarpal
gh attestation verify "oci://ghcr.io/pramodtkodag/dwarpal:$VERSION" --repo PramodTKodag/dwarpal
```

Step by step: [Verify a release](docs/operations.md#verify-a-release).

## Docs

- [Design](docs/design.md)
- [Operator guide](docs/operations.md)
- [Architecture decisions](docs/adr/)
- [Glossary](docs/glossary.md)

## License

[Apache-2.0](LICENSE)
````

- [ ] **Step 4.2: Ignore the quick start's certificate folders**

```bash
grep -nxE '/tls/|/tls-ca/' .gitignore
```

If both lines are present, leave `.gitignore` unchanged. Otherwise, add the missing ones under the `# Secrets` block:

```gitignore
/tls/
/tls-ca/
```

Then check:

```bash
mkdir -p tls tls-ca && touch tls/tls.crt tls-ca/ca.crt
git status --short --untracked-files=all | grep -E '^\?\? (tls|tls-ca)/' || echo ignored
rm tls/tls.crt tls-ca/ca.crt && rmdir tls tls-ca
```

Expected: `ignored`. The `rm` only removes the two empty files this step just created.

- [ ] **Step 4.3: Check that the tagline and sections are intact**

```bash
grep -cxF '**Dwarpal** (द्वारपाल, Hindi: "gatekeeper") — learns what your AI coding agents actually need, then locks them to just that.' README.md
grep -nE '^##+ ' README.md
```

Expected:
- `1`.
- These headings, in order: `## Why`, `## What it does`, `## Install`, `## Quick start`, `### With Docker Compose`, `### Without Docker`, `## Verification`, `## Docs`, `## License`.

- [ ] **Step 4.4: Commit**

```bash
git add README.md .gitignore
git commit -m "docs(readme): add install, Compose quick start and verification"
```

---

### Task 5: Full gate, push and open the PR

**Files:** none new.

**Interfaces:** produces one PR from `feat/plan-4-release` into `main`. The owner reviews and merges it; the executor never merges.

- [ ] **Step 5.1: Run the full gate once before pushing**

```bash
make check
"$(go env GOPATH)/bin/goreleaser" check
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
git status --short
git log --oneline main..HEAD
```

Expected:
- All three tools exit 0.
- `git status --short` prints nothing.
- Four commits:
  - `build: …`
  - `ci: …`
  - `docs: add operator guide …`
  - `docs(readme): …`

- [ ] **Step 5.2: Check that no commit carries AI attribution**

```bash
git log --format=%B main..HEAD | grep -inE 'co-authored-by|assisted-by|generated with' || echo clean
```

Expected: `clean`.

- [ ] **Step 5.3: Push and open the PR**

```bash
git push -u origin feat/plan-4-release
gh pr create --base main --head feat/plan-4-release \
  --title "Release pipeline, operator guide and README" \
  --body-file - <<'EOF'
## What

- GoReleaser v2.20.5 config:
  - Static binaries for darwin, linux and windows on amd64 and arm64.
  - Archives with LICENSE and README, checksums and syft SBOMs.
  - Keyless cosign bundle for `checksums.txt`.
  - Homebrew cask in `PramodTKodag/homebrew-tap`.
  - Changelog from Conventional Commits.
  - Version, commit and date injected through ldflags.
- Tag-triggered release workflow (all actions pinned by SHA):
  - Builds the root `Dockerfile` for linux/amd64 and linux/arm64 with buildx and QEMU, with `VERSION`/`COMMIT`/`DATE` build args, metadata-action tags and OCI labels, an SBOM and `mode=max` provenance.
  - Pushes `ghcr.io/pramodtkodag/dwarpal:<version>` and `:latest`, then attests the digest.
  - Runs GoReleaser, then attests every file in `checksums.txt`.
- `docs/operations.md`:
  - Docker Compose as the main install, using the published image.
  - TLS via internal CA or OpenSSL.
  - Every command through `docker compose run --rm`.
  - Export folders `export-<timestamp>/`.
  - Managed-settings telemetry and MDM paths.
  - Design-partner checklist, backup, upgrade, retention, release verification.
- README: Install, Compose quick start, Verification.

## Verified locally

- `make check`, `goreleaser check` and `actionlint` pass.
- `goreleaser release --snapshot --clean --skip=sign` builds 6 archives, SBOMs, checksums and the cask. The binary prints the expected version line.
- The root Dockerfile builds for both architectures with the workflow's build args.
- The guide's Compose path ran end to end in a throwaway clone: OpenSSL CA, `DWARPAL_IMAGE`, `token create`, healthy service, `/healthz` over TLS, `version`, `healthcheck`, and `export` refusing with exit 2 on an empty store.
- Not exercised: backup and restore. They need a Linux Docker host.

## Not done in this PR

Going public, the `main` ruleset, security settings, the tap repo, its token secret and the `v0.1.0` tag. Each needs the owner's approval after merge.
EOF
gh pr checks --watch
```

Expected:
- `gh pr create` prints the PR URL.
- `gh pr checks` ends with the `check` job passing.

Report to the owner:
- The PR URL and check status.
- The leftover local items: images `dwarpal-release-check:{native,other}` and `ghcr.io/pramodtkodag/dwarpal:0.0.0-docs-check`, and the volume `dwarpal-docs-check_dwarpal-data`. Offer to remove them; that needs approval.

Then stop. Continue to Task 6 only after the owner has merged this PR and approves going public.

---

### Task 6: Go public, protect `main`, cut `v0.1.0` (week 4, owner approval required)

**Files:** none. Every step changes GitHub settings or creates a tag.

**Interfaces:**
- Consumes the merged PR from Task 5 and the CI job named `check` (Plan 1).
- Produces:
  - A public repo with the `main` ruleset.
  - Secret scanning with push protection.
  - Private vulnerability reporting.
  - CodeQL default setup for Go.
  - The `PramodTKodag/homebrew-tap` repo.
  - The `HOMEBREW_TAP_GITHUB_TOKEN` secret.
  - Release `v0.1.0`.

On a private repo on GitHub Free, rulesets return 403 ("Upgrade to GitHub Pro or make this repository public"), secret scanning returns 422, and private vulnerability reporting returns 404. Artifact attestations also need a public repo on this plan. That is why visibility changes first, and the tag comes last.

**Every approval below is separate. A "yes" to one is not a "yes" to the next. If the owner declines, stop at that step and report.**

- [ ] **Step 6.1: Preconditions**

```bash
cd /Users/thesilentknight/Projects/Personal/dwarpal
gh pr view feat/plan-4-release --json state --jq .state
git switch main && git pull --ff-only
gh api "repos/PramodTKodag/dwarpal/commits/$(git rev-parse HEAD)/check-runs" \
  --jq '.check_runs[] | select(.name == "check") | .conclusion'
```

Expected: `MERGED`, a fast-forward, then `success`. Stop if any differs.

- [ ] **Step 6.2: Scan the full history for secrets before anything becomes public**

```bash
go run github.com/zricethezav/gitleaks/v8@v8.30.1 git --no-banner --redact --log-opts="--all" .
git ls-files | grep -iE '(^|/)\.env|\.pem$|\.key$|credential|secret' || echo "no sensitive files tracked"
git log --all --format=%B | grep -inE 'co-authored-by|assisted-by|generated with' || echo "no attribution in history"
```

Expected:
- gitleaks reports `no leaks found` and exits 0.
- `no sensitive files tracked`.
- `no attribution in history`.

If anything is found, stop and report it. Removing it means rewriting history, which is destructive and needs its own approval.

- [ ] **Step 6.3: Ask approval to make the repo public**

Use `AskUserQuestion`:
- Question: "Make PramodTKodag/dwarpal public now? Full history, issues and Actions logs become visible to everyone. The secret scan found nothing."
- Options:
  - "Yes, make it public (Recommended)"
  - "Not yet"

Continue only on yes.

```bash
gh repo edit PramodTKodag/dwarpal --visibility public --accept-visibility-change-consequences
gh repo view PramodTKodag/dwarpal --json visibility --jq .visibility
```

Expected: `PUBLIC`.

- [ ] **Step 6.4: Create the `main` ruleset**

The rules:
- `pull_request` with 0 approvals: a solo owner can't approve their own PR.
- `dismiss_stale_reviews_on_push` and `required_review_thread_resolution` are on.
- No code-owner requirement.
- The `check` status check is required, strict, and pinned to GitHub Actions (integration id 15368).

```bash
gh api --method POST repos/PramodTKodag/dwarpal/rulesets --input - <<'EOF'
{
  "name": "main",
  "target": "branch",
  "enforcement": "active",
  "bypass_actors": [],
  "conditions": {
    "ref_name": { "include": ["~DEFAULT_BRANCH"], "exclude": [] }
  },
  "rules": [
    { "type": "deletion" },
    { "type": "non_fast_forward" },
    { "type": "required_linear_history" },
    {
      "type": "pull_request",
      "parameters": {
        "required_approving_review_count": 0,
        "dismiss_stale_reviews_on_push": true,
        "require_code_owner_review": false,
        "require_last_push_approval": false,
        "required_review_thread_resolution": true
      }
    },
    {
      "type": "required_status_checks",
      "parameters": {
        "strict_required_status_checks_policy": true,
        "do_not_enforce_on_create": false,
        "required_status_checks": [
          { "context": "check", "integration_id": 15368 }
        ]
      }
    }
  ]
}
EOF
gh api repos/PramodTKodag/dwarpal/rules/branches/main --jq '[.[].type] | sort'
gh api repos/PramodTKodag/dwarpal/rules/branches/main \
  --jq '.[] | select(.type == "pull_request") | .parameters | {required_approving_review_count, dismiss_stale_reviews_on_push, require_code_owner_review, required_review_thread_resolution}'
gh api repos/PramodTKodag/dwarpal/rules/branches/main \
  --jq '.[] | select(.type == "required_status_checks") | .parameters | {strict_required_status_checks_policy, checks: [.required_status_checks[].context]}'
```

Expected:
1. The POST returns JSON with `"enforcement": "active"`.
2. `["deletion","non_fast_forward","pull_request","required_linear_history","required_status_checks"]`.
3. `{"required_approving_review_count":0,"dismiss_stale_reviews_on_push":true,"require_code_owner_review":false,"required_review_thread_resolution":true}`.
4. `{"strict_required_status_checks_policy":true,"checks":["check"]}`.

- [ ] **Step 6.5: Turn on secret scanning and push protection**

```bash
gh api --method PATCH repos/PramodTKodag/dwarpal --input - <<'EOF'
{
  "security_and_analysis": {
    "secret_scanning": { "status": "enabled" },
    "secret_scanning_push_protection": { "status": "enabled" }
  }
}
EOF
gh api repos/PramodTKodag/dwarpal \
  --jq '.security_and_analysis | {secret_scanning: .secret_scanning.status, push_protection: .secret_scanning_push_protection.status}'
```

Expected: `{"secret_scanning":"enabled","push_protection":"enabled"}`.

- [ ] **Step 6.6: Turn on private vulnerability reporting**

`SECURITY.md` already points reporters here.

```bash
gh api --method PUT repos/PramodTKodag/dwarpal/private-vulnerability-reporting
gh api repos/PramodTKodag/dwarpal/private-vulnerability-reporting --jq .enabled
```

Expected: `true`.

- [ ] **Step 6.7: Turn on CodeQL default setup for Go**

```bash
gh api --method PATCH repos/PramodTKodag/dwarpal/code-scanning/default-setup \
  -f state=configured -f query_suite=default -f 'languages[]=go'
gh api repos/PramodTKodag/dwarpal/code-scanning/default-setup --jq '{state, languages, query_suite}'
```

Expected:
- The PATCH returns a `run_id` and `run_url`.
- Then `{"state":"configured","languages":["go"],"query_suite":"default"}`.
- The first CodeQL run appears in `gh run list --limit 3` within minutes.

- [ ] **Step 6.8: Ask approval to create the Homebrew tap repo**

Use `AskUserQuestion`:
- Question: "Create the public repo PramodTKodag/homebrew-tap for the Dwarpal cask? Releases will push `Casks/dwarpal.rb` to it."
- Options:
  - "Yes, create it (Recommended)"
  - "Skip Homebrew for v0.1.0"

If the owner skips: Homebrew publishing will fail with no token. Stop and ask whether to remove `homebrew_casks` from `.goreleaser.yaml` in a PR before tagging. Never tag a release known to fail a step.

On yes:

```bash
gh repo create PramodTKodag/homebrew-tap --public --add-readme \
  --description "Homebrew tap for Dwarpal"
gh repo view PramodTKodag/homebrew-tap --json visibility,defaultBranchRef --jq '{visibility, branch: .defaultBranchRef.name}'
```

Expected: `{"visibility":"PUBLIC","branch":"main"}`.

- [ ] **Step 6.9: Owner creates the tap token and secret**

Ask the owner to do this themselves; never handle the token.

1. GitHub → Settings → Developer settings → Fine-grained personal access tokens → Generate new token:
   - Resource owner: `PramodTKodag`.
   - Repository access: only `PramodTKodag/homebrew-tap`.
   - Permissions: Contents, Read and write.
   - Expiration: 90 days, with a calendar reminder to rotate it.
2. In their own terminal, run `gh secret set HOMEBREW_TAP_GITHUB_TOKEN --repo PramodTKodag/dwarpal` and paste the token at the prompt.

Then verify that only the name exists:

```bash
gh secret list --repo PramodTKodag/dwarpal --json name --jq '.[].name' | grep -x HOMEBREW_TAP_GITHUB_TOKEN
```

Expected: `HOMEBREW_TAP_GITHUB_TOKEN`.

- [ ] **Step 6.10: Ask approval to tag `v0.1.0`**

Re-check `main` first:

```bash
git switch main && git pull --ff-only
gh api "repos/PramodTKodag/dwarpal/commits/$(git rev-parse HEAD)/check-runs" \
  --jq '.check_runs[] | select(.name == "check") | .conclusion'
"$(go env GOPATH)/bin/goreleaser" check
git tag --list 'v*'
```

Expected: `success`, `1 configuration file(s) validated`, and no existing `v*` tags.

Use `AskUserQuestion`:
- Question: "Tag `v0.1.0` on main at <short SHA> and push it? This starts the public release: GHCR image, GitHub release, Homebrew cask."
- Options:
  - "Yes, tag and release v0.1.0 (Recommended)"
  - "Not yet"

On yes:

```bash
git tag -a v0.1.0 -m "v0.1.0"
git push origin v0.1.0
sleep 10
gh run list --workflow release.yml --limit 1
gh run watch "$(gh run list --workflow release.yml --limit 1 --json databaseId --jq '.[0].databaseId')" --exit-status
```

Expected: the run ends with `✓`, and every step is green, including "Attest image" and "Attest release archives and SBOMs".

If it fails, report the failing step and log excerpt. Do not delete or move the tag without a separate approval; that is destructive.

- [ ] **Step 6.11: Make the GHCR package public (owner, in the UI)**

New GHCR packages start private. Use `AskUserQuestion`:
- Question: "Make the ghcr.io/pramodtkodag/dwarpal package public so anyone can pull it?"
- Options:
  - "Yes (Recommended)"
  - "Keep it private"

On yes, the owner opens `https://github.com/users/PramodTKodag/packages/container/dwarpal/settings` → Danger Zone → Change visibility → Public. Then verify anonymously:

```bash
docker logout ghcr.io
docker pull ghcr.io/pramodtkodag/dwarpal:0.1.0
docker pull ghcr.io/pramodtkodag/dwarpal:latest
docker run --rm ghcr.io/pramodtkodag/dwarpal:0.1.0 version
docker buildx imagetools inspect ghcr.io/pramodtkodag/dwarpal:0.1.0 --format '{{json .Manifest.Manifests}}' | jq -r '.[].platform | "\(.os)/\(.architecture)"' | sort -u
```

Expected:
- Both pulls succeed without login.
- `dwarpal 0.1.0 (<full SHA of v0.1.0>, <commit date>)`.
- `linux/amd64`, `linux/arm64` and `unknown/unknown`. The last entry is the buildx SBOM and provenance attestation manifest.

- [ ] **Step 6.12: Verify the release end to end**

```bash
command -v cosign || brew install cosign
VERIFY="$(mktemp -d)" && cd "$VERIFY"
VERSION=0.1.0
gh release download "v$VERSION" --repo PramodTKodag/dwarpal \
  --pattern 'checksums.txt*' --pattern "dwarpal_${VERSION}_darwin_arm64.tar.gz" --pattern "dwarpal_${VERSION}_darwin_arm64.tar.gz.sbom.json"
cosign verify-blob \
  --certificate-identity "https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/v$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --bundle checksums.txt.sigstore.json checksums.txt
grep "dwarpal_${VERSION}_darwin_arm64.tar.gz\$" checksums.txt | shasum -a 256 -c -
gh attestation verify "dwarpal_${VERSION}_darwin_arm64.tar.gz" --repo PramodTKodag/dwarpal
gh attestation verify "oci://ghcr.io/pramodtkodag/dwarpal:$VERSION" --repo PramodTKodag/dwarpal
jq -r .spdxVersion "dwarpal_${VERSION}_darwin_arm64.tar.gz.sbom.json"
gh release view "v$VERSION" --repo PramodTKodag/dwarpal --json assets --jq '.assets | length'
gh api repos/PramodTKodag/homebrew-tap/contents/Casks/dwarpal.rb --jq .name
brew install --cask pramodtkodag/tap/dwarpal && dwarpal version
cd /Users/thesilentknight/Projects/Personal/dwarpal
```

Expected:
- `Verified OK`.
- `dwarpal_0.1.0_darwin_arm64.tar.gz: OK`.
- `✓ Verification succeeded!`, twice.
- `SPDX-2.3` (any `SPDX-2.x`).
- `14` assets: 6 archives, 6 SBOMs, `checksums.txt` and `checksums.txt.sigstore.json`.
- `dwarpal.rb`.
- `dwarpal 0.1.0 (<full SHA>, <commit date>)`. If macOS blocks the binary, follow the cask caveat. That is expected for an unsigned binary.

- [ ] **Step 6.13: Report to the owner**

Report:
- The release URL.
- The image digest, from `docker buildx imagetools inspect ghcr.io/pramodtkodag/dwarpal:0.1.0 --format '{{json .Manifest}}' | jq -r .digest`.
- Each verified setting: visibility, ruleset, secret scanning, push protection, private vulnerability reporting, CodeQL.
- The verification results from Step 6.12.
- Anything skipped or declined.
