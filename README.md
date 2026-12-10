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
4. **Lock.** Dwarpal exports native Claude Code settings: per-repo `.claude/settings.json` files and, for a team (`dwarpal export` or `dwarpal report --company`), a company managed-settings file. A solo `dwarpal report` writes the repo files only and merges the deny list into each. You review them in a normal pull request.

Dwarpal never enforces anything itself and installs nothing on laptops: Claude Code enforces the rules.

## Install

**Native binary** (one developer, this machine): Homebrew or a release archive, below. It runs on `127.0.0.1`; see [Quick start](#quick-start).

**Docker Compose** (a shared team server): clone this repo at a release tag and use its `compose.yaml`. See the [operator guide](docs/operations.md#install-with-docker-compose), which pins the image by a verified digest. The image is `ghcr.io/pramodtkodag/dwarpal` (linux/amd64, linux/arm64).

**Homebrew** (cask):

```sh
brew install --cask pramodtkodag/tap/dwarpal
```

[Verify the release](#verification) first. Check that your Homebrew installs casks on your platform; on Linux it may not, so use a release archive there. The macOS binary is not signed by Apple; see the [operator guide](docs/operations.md#install-without-docker) if macOS blocks it.

**Release archives** for macOS, Linux and Windows (amd64, arm64) are on the [releases page](https://github.com/PramodTKodag/dwarpal/releases): `dwarpal_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows), with `checksums.txt`, `checksums.txt.sigstore.json` and an SBOM per archive. Verify them first (see [Verification](#verification)).

**From source** (Go 1.26+):

```sh
CGO_ENABLED=0 go install github.com/PramodTKodag/dwarpal/cmd/dwarpal@v0.1.0
```

## Quick start

### Solo, native

[Verify the download](#verification) first. Then, on macOS or Linux:

```sh
dwarpal setup                     # init + client setup: config, ingest token and databases in your per-user directories, then a diff of ~/.claude/settings.json and a question before it writes
dwarpal serve                     # try it in the foreground; Ctrl-C stops it
dwarpal service install           # optional: writes a LaunchAgent or systemd --user unit and prints the command that starts it
claude --permission-mode default  # work as usual and approve pop-ups
dwarpal doctor                    # server, token, settings and events in one check
dwarpal report --repos ~/code --out ./dwarpal-out
```

`dwarpal serve` keeps the terminal, so run `claude` and `doctor` in a second terminal while it runs, or use `dwarpal service install` to keep it running in the background (`doctor` fails its server check when nothing is serving). Start the server before `claude`: events sent while it is down are dropped, not queued. `setup` without a terminal needs `--yes`. `dwarpal init` and `dwarpal client setup` still exist if you want the two steps apart; `setup` takes only `--data-dir` and `--yes` of their options. `report` runs suggest, replay and export in one step; `~/code` is a folder whose immediate children are your git checkouts. Read `report.md` in the new `export-<timestamp>` folder first. The export is private, so never commit it. A solo `report` writes only your repo rule files (copy each into its repository through a pull request), `report.md` and `diff.patch`; it merges the deny list into each repo file, so the deny list still wins. Pass `--company` for a team export that also writes `company/managed-settings.json`; add `--ingest-token-file` to it only when that file needs the ingest token header (alone it is an error). `report` never puts your per-user ingest token in the export; the client helper sends the token.

> **Only approved pop-ups teach Dwarpal.** Auto mode and `--dangerously-skip-permissions` produce no approvals, so they teach nothing. `doctor` warns when that is all it has seen. `init` sets the solo thresholds (`min_developers: 1`, `min_calls: 3`): a command becomes a suggestion once at least 3 approved calls generalize to it. If you rejected a matching call, it is suggested as `ask`, not `allow`.

Where things live:

| | macOS | Linux |
|---|---|---|
| Config and `ingest-token` | `~/Library/Application Support/dwarpal/` | `$XDG_CONFIG_HOME/dwarpal` or `~/.config/dwarpal` |
| Databases (`data_dir`) | `~/Library/Application Support/dwarpal/data` | `$XDG_DATA_HOME/dwarpal` or `~/.local/share/dwarpal` |

`--config <path>` or `DWARPAL_CONFIG` selects another config file. Windows has no per-user default: pass one of them on every command, and `--data-dir` to `setup` (or `init`). `client setup` and `client undo` find `~/.claude` through `HOME`, and `service install` refuses on Windows.

- **Port 4318 busy** (another OpenTelemetry collector)? Change `listen` in `dwarpal.yaml` (it must stay on `127.0.0.1`, `::1` or `localhost`), restart `dwarpal serve`, and run `dwarpal client setup` again; it updates the endpoint.
- **Undo.** `dwarpal client undo` puts your settings file back as it was before the first `client setup`. The first write keeps your original `settings.json` as a `0600` copy in the config directory (it can hold secrets), so keep `--config` in a private directory, not in a repository. The copy is made with a hard link; on a filesystem without hard links `client setup` fails and does not change `settings.json`.
- **After `dwarpal token rotate`**, restart Claude Code. A running session caches the headers helper's output (about 29 minutes by default), so it keeps sending the old token, and dwarpal refuses it (401), until you restart.
- **After moving or upgrading the binary** (for example `brew upgrade dwarpal`), run `dwarpal client setup` and, if you use the service, stop it with the command `service install` printed, run `dwarpal service uninstall`, run `dwarpal service install`, then run the start command it prints: both bake in the binary's path, and `service install` refuses to overwrite a unit that differs. `dwarpal doctor` warns when the settings point at another binary.
- **A static `OTEL_EXPORTER_OTLP_HEADERS`** in the `env` of your settings can override the token header. `client setup` and `doctor` warn about it; remove it. They do not look at your shell environment, so unset it there too.
- **`doctor` changes nothing and writes no data.** While the server is stopped, SQLite may create its own `0600` `-wal` and `-shm` files next to the databases.

### Team server with Docker Compose

This is the shared-server path: Dwarpal runs in a container behind TLS, and managed settings send every laptop's telemetry to it (see the [operator guide](docs/operations.md)). The steps below are a throwaway one-machine trial of that stack. A container is only reachable over TLS, so the first step makes a throwaway local CA and a `localhost` certificate (OpenSSL 3+; the `/usr/bin/openssl` on macOS is LibreSSL, so use Homebrew's OpenSSL 3 or replace `-noenc` with `-nodes`). The low `learn` thresholds are for this trial only: they let one developer produce rules, and a real team keeps the defaults.

```sh
git clone --depth 1 --branch v0.1.0 https://github.com/PramodTKodag/dwarpal && cd dwarpal

mkdir -p -m 0700 tls-ca   # holds the CA key: keep it private
mkdir -p tls
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -days 30 \
  -keyout tls-ca/ca.key -out tls-ca/ca.crt -subj "/CN=Dwarpal demo CA" \
  -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign,cRLSign"
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc \
  -keyout tls/tls.key -out tls-ca/tls.csr -subj "/CN=localhost"
printf '%s\n' 'basicConstraints=critical,CA:FALSE' 'keyUsage=critical,digitalSignature' \
  'extendedKeyUsage=serverAuth' 'subjectAltName=DNS:localhost,IP:127.0.0.1' > tls-ca/server.ext
openssl x509 -req -in tls-ca/tls.csr -CA tls-ca/ca.crt -CAkey tls-ca/ca.key -CAcreateserial \
  -days 30 -extfile tls-ca/server.ext -out tls/tls.crt
chmod 0600 tls/tls.key
```

**Linux only:** the container user (uid 65532) must be able to read the key, so run `sudo chown 65532:65532 tls/tls.key`. `tls/` stays readable (mode 0755) on purpose: the container user must be able to open it, and only the key is private. Docker Desktop on macOS and Windows does not need the `chown`.

**Port 4318 busy?** Check with `lsof -nP -iTCP:4318 -sTCP:LISTEN` and `docker ps`. If something already uses it, `docker compose up` fails with "port is already allocated". Pick another host port (4319 here) and make three changes:

- Run `export DWARPAL_PORT=4319` in the shell that runs `docker compose up`. Export it again in any new shell that runs `docker compose up`. The container still listens on 4318 inside.
- Set `public_url: https://localhost:4319` in `dwarpal.yaml` below.
- Use `OTEL_EXPORTER_OTLP_ENDPOINT=https://localhost:4319` when you start Claude Code.

Then write the config and start the service:

```sh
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
docker compose run --rm -T dwarpal token create      # prints the ingest token once; you paste it in the next step
docker compose up -d --no-build
docker compose ps                                  # wait for "(healthy)"
docker compose exec dwarpal /dwarpal healthcheck   # exit 0 means healthy
```

This pulls the image by tag. To pin a verified digest, as a team install should, follow the [operator guide](docs/operations.md#2-use-the-published-verified-image). To build the image from source instead, clone without `--branch`, skip `DWARPAL_IMAGE` and `pull`, and run `docker compose up -d --build`.

In a second terminal, in the same folder, start Claude Code with telemetry pointed at Dwarpal. Work as usual for a while (see the note below on what Dwarpal learns from).

Run these two lines by themselves first and paste the token when prompted; pasting the whole block at once would feed the next lines to `read`.

```sh
printf 'Paste the ingest token, then press Enter (nothing is shown as you paste): '
read -rs DWARPAL_TOKEN; echo
```

Then the rest:

```sh
export NODE_EXTRA_CA_CERTS="$PWD/tls-ca/ca.crt"   # trust the demo CA
export CLAUDE_CODE_ENABLE_TELEMETRY=1
export OTEL_LOGS_EXPORTER=otlp
export OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf
export OTEL_EXPORTER_OTLP_ENDPOINT=https://localhost:4318
export OTEL_EXPORTER_OTLP_HEADERS="Authorization=Bearer $DWARPAL_TOKEN"
export OTEL_LOG_TOOL_DETAILS=1
export OTEL_METRICS_INCLUDE_REPOSITORY=true
claude
```

**Dwarpal learns only from permission pop-ups you approve.** If `suggest` prints `Suggestions (0)`, this is the usual reason.

- Run Claude Code in the default permission mode, so it asks.
- Auto mode and `--dangerously-skip-permissions` show no pop-ups, so they teach Dwarpal nothing.
- Commands Claude Code already allows without asking (for example `git status`) teach it nothing either.
- A command becomes a rule only after you approved the same asking command at least `min_calls` times (3 in this demo config).

Then, back in the first terminal, learn, test and export. `~/code` is a folder whose immediate children are your git checkouts; on Linux it must be readable by uid 65532.

```sh
docker compose run --rm -v ~/code:/repos:ro dwarpal suggest --repos /repos   # candidate rules and drift since the last export
docker compose run --rm -v ~/code:/repos:ro dwarpal replay --repos /repos    # test them against your history; exit 2 means over-broad
mkdir -p dwarpal-out                       # Linux: sudo install -d -m 0700 -o 65532 -g 65532 ./dwarpal-out
docker compose run --rm -v ~/code:/repos:ro -v ./dwarpal-out:/out \
  dwarpal export --repos /repos --out /out # writes dwarpal-out/export-<timestamp>/ for you to review
```

`export` exits 2 until the latest `replay` passes, and on a fresh install with no suggestions yet. Read `report.md` in the export first, including its warnings. The export is private (folders `0700`, files `0600`). Docker Desktop on macOS and Windows needs no Linux step. On Linux the export folder is owned by uid 65532, so hand it over with root:

```sh
# Linux only
install -d -m 0700 ~/dwarpal-exports
sudo sh -c 'mv ./dwarpal-out/export-* "$1"' sh ~/dwarpal-exports
sudo chown -R "$(id -u):$(id -g)" ~/dwarpal-exports
```

To run Dwarpal for a team, with an internal CA, MDM-managed settings and a design-partner checklist, see the [operator guide](docs/operations.md).

## Verification

Every release is built by GitHub Actions from a semver tag (`vX.Y.Z`, or `vX.Y.Z-rc.N` for a pre-release) on a commit on `main`:
- Its checksum file is signed with cosign (keyless). Verifying the bundle needs cosign v3 or later.
- Each archive has a syft SBOM.
- GitHub attests the archives and the image.

```sh
VERSION=0.1.0
gh release download "v$VERSION" --repo PramodTKodag/dwarpal \
  --pattern 'checksums.txt*' --pattern "dwarpal_${VERSION}_linux_amd64.tar.gz"

cosign verify-blob \
  --certificate-identity "https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/v$VERSION" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --bundle checksums.txt.sigstore.json checksums.txt
# The archive matches the signed checksum (macOS: shasum -a 256 -c -).
grep "dwarpal_${VERSION}_linux_amd64.tar.gz\$" checksums.txt | sha256sum -c -
gh attestation verify "dwarpal_${VERSION}_linux_amd64.tar.gz" --repo PramodTKodag/dwarpal \
  --cert-identity "https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/v$VERSION"
gh attestation verify "oci://ghcr.io/pramodtkodag/dwarpal:$VERSION" --repo PramodTKodag/dwarpal \
  --cert-identity "https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/v$VERSION"
```

Step by step, with the checksum check and expected output: [Verify a release](docs/operations.md#verify-a-release).

## Docs

- [Design](docs/design.md)
- [Operator guide](docs/operations.md)
- [Architecture decisions](docs/adr/)
- [Glossary](docs/glossary.md)

## License

[Apache-2.0](LICENSE)
