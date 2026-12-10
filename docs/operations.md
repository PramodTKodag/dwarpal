# Operating Dwarpal

This guide is for the platform lead who runs Dwarpal for a team. A single developer on one machine wants the [solo quick start in the README](../README.md#solo-native) instead. It covers installing with Docker Compose (or natively), TLS, the ingest token, turning on telemetry on laptops, onboarding a design-partner team, backup, upgrade, retention, release verification, and what a maintainer does when a release run fails.

## How it fits together

- One `dwarpal serve` container receives Claude Code telemetry over OTLP/HTTP on port 4318, at `POST /v1/logs`.
- Laptops send it because a managed-settings file, shipped through MDM, turns telemetry on and points it at the server.
- You run `suggest`, `replay` and `export` as one-off containers against the same data volume.
- Dwarpal makes no outbound network calls and installs nothing on laptops.

## Install with Docker Compose

You need Docker Engine with the Compose and buildx plugins on a Linux host, plus `git`, `jq` and the GitHub CLI (`gh`). Verification uses `gh`, so run `gh auth login` first.

### 1. Get `compose.yaml` at the release you're installing

```sh
sudo git clone --depth 1 --branch v0.1.0 https://github.com/PramodTKodag/dwarpal /opt/dwarpal
cd /opt/dwarpal
```

### 2. Use the published, verified image

Look up the image digest, verify the attestation for that digest, then pin it. Details are in [Verify a release](#verify-a-release). The steps are chained with `&&`: if the digest lookup or the verification fails, nothing is written to `.env` and nothing is pulled.

```sh
DIGEST="$(sudo docker buildx imagetools inspect ghcr.io/pramodtkodag/dwarpal:0.1.0 --format '{{json .Manifest}}' | jq -r .digest)"
printf '%s\n' "$DIGEST" | grep -Eq '^sha256:[0-9a-f]{64}$' \
  && gh attestation verify "oci://ghcr.io/pramodtkodag/dwarpal@$DIGEST" --repo PramodTKodag/dwarpal \
       --cert-identity "https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/v0.1.0" \
  && printf 'DWARPAL_IMAGE=ghcr.io/pramodtkodag/dwarpal:0.1.0@%s\n' "$DIGEST" | sudo tee /opt/dwarpal/.env \
  && sudo docker compose pull
```

Expected: `gh` prints `✓ Verification succeeded!`, `tee` echoes the `DWARPAL_IMAGE=…@sha256:…` line, and `pull` finishes. If `gh` prints an error, stop: do not create `.env` by hand. If none of those three outputs appear (for example, the digest lookup printed nothing), stop: nothing was written to `.env` and nothing was pulled. The digest pins exactly the image you verified; tags can move.

`compose.yaml` reads the image name from `DWARPAL_IMAGE`. The `.env` file next to `compose.yaml` holds it; Compose loads that file on every command, so `run`, `up` and `pull` all use the same image. The file holds no secret.

- `tee` replaces the whole file. If you already keep other settings in `.env`, edit the `DWARPAL_IMAGE` line instead.
- Without `DWARPAL_IMAGE`, Compose falls back to the `:dev` tag, which is not published.
- If another service on the host already uses port 4318, add `DWARPAL_PORT=<port>` to the same `.env`. The container still listens on 4318. Laptops must then send to the host port, so put that port in `public_url` (step 4).
- Docker publishes the port on every interface and bypasses `ufw` and plain `iptables` INPUT rules, so a host firewall may not restrict it. To bind one interface, set `DWARPAL_PORT=<ip>:4318` (the value replaces the host part of the `ports` entry in `compose.yaml`). Restrict access at the network edge too.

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
- `learn` thresholds decide when a repeated, human-approved call becomes a suggestion (a candidate rule that passed every gate). Keep `min_developers` at 3 or more for a real team: one developer alone should not be able to shape a team rule.
- To add your own deny rules, set `deny_list.extra_file`. The file is a YAML list of `rule` and `reason` pairs (for example `- rule: "Bash(terraform destroy:*)"` and `reason: "no destroys from the agent"`). Deny rules always win. Mount a dedicated read-only file for it with a Compose override, rather than putting it in `./tls/`. Create `compose.override.yaml` next to `compose.yaml`; Compose loads it automatically:

  ```yaml
  services:
    dwarpal:
      volumes:
        - ./deny-extra.yaml:/etc/dwarpal/deny-extra.yaml:ro
  ```

  Then set `deny_list.extra_file: /etc/dwarpal/deny-extra.yaml`. The file must be readable by uid 65532.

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

Each command except the health check runs as a one-off container on the same volume. `serve` keeps running meanwhile; analysis jobs take a lock (`<data_dir>/jobs.lock`), so they never run in parallel. Run them from `/opt/dwarpal`. The table omits `sudo` for readability; on a Linux host where Docker needs root, put `sudo` in front of each `docker`.

| Task | Command |
|---|---|
| Version | `docker compose run --rm dwarpal version` |
| Health (inside the running service) | `docker compose exec dwarpal /dwarpal healthcheck` |
| Create the token | `docker compose run --rm -T dwarpal token create` |
| Rotate the token | `docker compose run --rm -T dwarpal token rotate` |
| Learn suggestions (candidates that passed every gate) | `docker compose run --rm -v /srv/checkouts:/repos:ro dwarpal suggest --repos /repos` |
| Test them | `docker compose run --rm -v /srv/checkouts:/repos:ro dwarpal replay --repos /repos` (add `--format json` for JSON) |
| Export | see below |

Pass the same `--repos` (and `--company-file`, below) to `suggest`, `replay` and `export`. Rules a human removed are detected only in the files the command reads.

`replay` exits 2 when a proposed rule would newly allow a call a human rejected, or when a new allow rule the matcher cannot verify could cover one. Only rules Dwarpal itself proposes count as over-broad; rules already in your files do not.

Export reads your repo checkouts and writes to a folder on the host. The output is private: folders are `0700` and files `0600`, because the company file can hold the ingest token. The default `--out` is `dwarpal-out`. In a container that path is on the read-only root filesystem, so always mount a folder and pass `--out`.

On a Linux host the container writes as uid 65532. The folder you mount must be writable by that user, and we recommend it is not group- or world-writable, so create it owned by uid 65532 with mode `0700`. That also means your own shell cannot list or read it: you need `sudo` for the parent folder, and to hand an export to yourself:

```sh
# Linux only: let the container user (uid 65532) write the output folder.
sudo install -d -m 0700 -o 65532 -g 65532 ./dwarpal-out

sudo docker compose run --rm \
  -v /srv/checkouts:/repos:ro \
  -v ./dwarpal-out:/out \
  dwarpal export --repos /repos --out /out

# Linux only: ./dwarpal-out is owned by uid 65532 with mode 0700, so only root can expand the glob.
# Root moves the exports into a folder of yours, then hands them over.
install -d -m 0700 ~/dwarpal-exports
sudo sh -c 'mv ./dwarpal-out/export-* "$1"' sh ~/dwarpal-exports
sudo chown -R "$(id -u):$(id -g)" ~/dwarpal-exports
```

The exports now sit in `~/dwarpal-exports/export-<timestamp>/`, owned by you, still with modes `0700`/`0600`. Docker Desktop on macOS and Windows needs neither Linux step; there, a plain `mkdir -p dwarpal-out` is enough. On Linux, the checkouts folder must also be readable by uid 65532.

- `--repos` is a directory whose immediate children are git checkouts. Dwarpal matches each one to telemetry by the `origin` URL in its `.git/config`. It reads the file directly, so no `git` is needed in the image.
- Each run writes a new folder, `dwarpal-out/export-<YYYYMMDDTHHMMSSZ>/`:

  ```
  export-20261208T101500Z/
    company/managed-settings.json
    repos/<host>/<owner>/<repo>/.claude/settings.json
    diff.patch
    report.md
  ```

  Earlier runs stay as they are. A run that fails removes its temporary `.tmp-*` folder, so it never leaves a partial export.
- `dwarpal report` is the solo shortcut for this folder. It writes the repo files, `report.md` and `diff.patch`, with no `company/` and no company-file warnings. With no company file to carry the deny list, it merges the deny list (built-ins, `deny_list.extra_file`, minus `deny_list.disable`) into `permissions.deny` of every repo file it writes, and `diff.patch` shows it. Merging never removes an entry, so turning a deny entry off later does not take it out of repo files already written. Rules that apply company-wide are skipped, with one warning each. `dwarpal report --company` is the team opt-in: it adds the company file and those rules, and keeps the deny list out of the repo files. It has no `--company-file`, so it always builds the company file from scratch and warns about it.
- To put the ingest token into the company file, mount it read-only and pass `--ingest-token-file`:

  ```sh
  sudo docker compose run --rm -v /srv/checkouts:/repos:ro -v ./dwarpal-out:/out \
    -v /root/dwarpal-ingest.token:/run/dwarpal/ingest.token:ro \
    dwarpal export --repos /repos --out /out --ingest-token-file /run/dwarpal/ingest.token
  ```

  Dwarpal only checks that the token file is a regular file it can read; it does not check the owner or mode. Inside the container that reader is uid 65532, so create the file owned by that user and readable by nobody else. Do not put the token on a command line or in your shell history: paste it when `read` prompts (nothing is echoed).

  ```sh
  sudo bash -c 'umask 077; read -rsp "Ingest token: " t; printf "%s\n" "$t" > /root/dwarpal-ingest.token'
  sudo chown 65532:65532 /root/dwarpal-ingest.token
  sudo chmod 0400 /root/dwarpal-ingest.token
  ```

  Without `--ingest-token-file`, export warns that the company file has no `OTEL_EXPORTER_OTLP_HEADERS`. A solo setup does not need it: the client helper sends the token. `report --company` takes the same flag; `report` without `--company` writes no company file and refuses `--ingest-token-file`. Neither reads the per-user `ingest-token` file on its own.
- If laptops already get a managed-settings file, pass the current one read-only with `--company-file` (for example `-v /srv/mdm/managed-settings.json:/run/dwarpal/managed-settings.json:ro … --company-file /run/dwarpal/managed-settings.json`), to `suggest` and `replay` too. Without it, export warns and generates the company file from scratch, and shipping it replaces your other managed settings. Export also warns when that file sets `OTEL_EXPORTER_OTLP_LOGS_ENDPOINT`, `_HEADERS` or `_PROTOCOL`, which override the endpoint Dwarpal writes; remove them.
- Exit codes:
  - 0: ok.
  - 1: error.
  - 2: replay did not pass, or over-broad rules were found. `export` refuses to run until the latest replay of the latest suggestion set passes; on a fresh install, with no suggestions yet, it also exits 2.
- Ship the output by hand:
  - Each `repos/<host>/<owner>/<repo>/.claude/settings.json` (for example `repos/github.com/acme/api/…`) goes in a PR to that repo. Copy only that file into the repo.
  - `company/managed-settings.json` goes through MDM.
  - Read `report.md` first, including its warnings.
- With `--ingest-token-file`, the company file holds the ingest token. It reaches every laptop, where the managed-settings file can be read by local users unless your MDM restricts it, and it is visible in your MDM console. The token is write-only, but treat the file as sensitive: never commit `company/` or the whole export folder, and never paste the company file into a ticket. If it leaks, run `token rotate` and ship the new file. `diff.patch` masks the token, but share it only with reviewers.

## Install without Docker

Every release is signed and attested; verify before installing.

- **Homebrew:** `brew install --cask pramodtkodag/tap/dwarpal`. This is a Homebrew cask. Check that your Homebrew installs casks on your platform; on Linux it may not, in which case use the release archive. The macOS binary is not signed by Apple. If macOS blocks it, verify the release, then run `xattr -dr com.apple.quarantine "$(brew --caskroom)/dwarpal"`.
- **Release archive:**
  - Download `dwarpal_<version>_<os>_<arch>.tar.gz` (`.zip` on Windows), plus `checksums.txt` and `checksums.txt.sigstore.json`, from the [releases page](https://github.com/PramodTKodag/dwarpal/releases). Each archive also has an SBOM, `<archive>.sbom.json`.
  - Verify them.
  - Then: `tar -xzf dwarpal_<version>_linux_amd64.tar.gz dwarpal && sudo install -m 0755 dwarpal /usr/local/bin/dwarpal`.
- **From source (Go 1.26+):** `CGO_ENABLED=0 go install github.com/PramodTKodag/dwarpal/cmd/dwarpal@v0.1.0`.

Native runs read the config from `--config <path>`, or the `DWARPAL_CONFIG` environment variable, or `dwarpal.yaml` in the per-user config directory (macOS `~/Library/Application Support/dwarpal/`; Linux `$XDG_CONFIG_HOME/dwarpal` or `~/.config/dwarpal`). Windows has no per-user default, so there pass `--config` or set `DWARPAL_CONFIG`. A server install should name its config explicitly, as the systemd unit below does with `DWARPAL_CONFIG`. Use the same keys as above, with native paths for `data_dir` and the `tls` files. For one developer on one machine, `dwarpal setup` (or `dwarpal init` alone) writes this config and the token for you; see the [README](../README.md#solo-native).

A minimal systemd unit for the native binary (`/etc/systemd/system/dwarpal.service`). Create the user first with `sudo useradd --system --no-create-home --shell /usr/sbin/nologin dwarpal`. Put the config in `/etc/dwarpal/dwarpal.yaml` with `data_dir: /var/lib/dwarpal`.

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

The TLS key must be readable by the user `dwarpal` (for example `sudo install -m 0600 -o dwarpal -g dwarpal tls.key /etc/dwarpal/tls/tls.key`).

Start the unit first: `sudo systemctl enable --now dwarpal`. That creates `/var/lib/dwarpal`; `token create` fails before it exists. Until a token exists, ingest answers 401.

Run every other command as the same user: `sudo -u dwarpal dwarpal <command> --config /etc/dwarpal/dwarpal.yaml`, for example `token create`. For `export`, pass `--out` a folder that user can write (the default `dwarpal-out` lands in the current directory), and make sure that user can read the `--repos` checkouts.

## TLS certificates

Dwarpal serves TLS itself, with TLS 1.2 or later. Plain HTTP is allowed only when `listen` is a loopback address (`127.0.0.1`, `::1` or `localhost`); otherwise startup fails. A container is never reachable on loopback from laptops, so a containerized Dwarpal always needs TLS.

**Host and Origin rules.** Dwarpal checks every request's `Host` header against an allowlist of hostnames only (the port is ignored). `127.0.0.1`, `localhost` and `::1` are always allowed, and in TLS mode so is the host of `public_url`. Any other `Host` gets 421, and any request carrying an `Origin` header gets 403. So laptops must send to the `public_url` hostname, not to a bare IP or another alias, and a reverse proxy in front must forward a `Host` that matches. With TLS enabled, set `public_url`: while it is empty, only loopback requests are accepted. A loopback solo install is unaffected.

**Prefer your company's internal CA.**
- Ask it for a server certificate whose subject alternative names include the host in `public_url`.
- `localhost` and `127.0.0.1` are optional. The container healthcheck connects over loopback and checks the certificate against `127.0.0.1`, then `localhost`, then the first DNS name in the certificate, so the public host alone works.
- Make sure Claude Code on each laptop trusts that CA. Claude Code's [network documentation](https://code.claude.com/docs/en/network-config#ca-certificate-store) says it trusts the operating system's certificate store by default, but that depends on the install type and runtime version, so check it on your platforms. If it does not, set `NODE_EXTRA_CA_CERTS` to the CA file in the environment that launches Claude Code.

**If you have no internal CA**, create a small one for Dwarpal with OpenSSL 3 or later (`-noenc` needs it). The `/usr/bin/openssl` on macOS is LibreSSL and does not have `-noenc`; use Homebrew's OpenSSL 3, or replace `-noenc` with `-nodes`. Keep the CA key out of `./tls/` and off the server once you're done: store `ca.key` offline and protected (an encrypted disk or a password manager), because you need it only to sign new certificates.

```sh
mkdir -p -m 0700 ~/dwarpal-ca && cd ~/dwarpal-ca

# 1. The CA (valid 5 years). Guard ca.key: whoever holds it can impersonate any host to laptops that trust ca.crt.
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -days 1825 \
  -keyout ca.key -out ca.crt -subj "/CN=Dwarpal internal CA" \
  -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign,cRLSign"

# 2. The server key and signing request.
openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc \
  -keyout tls.key -out tls.csr -subj "/CN=dwarpal.example.internal"

# 3. Sign it for about 13 months, naming the public host and loopback.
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
sudo install -d -m 0755 /opt/dwarpal/tls
sudo install -m 0644 tls.crt /opt/dwarpal/tls/tls.crt
sudo install -m 0600 -o 65532 -g 65532 tls.key /opt/dwarpal/tls/tls.key
```

Ship `ca.crt` to laptops through MDM, into the system trust store. To test on a single machine instead, start Claude Code with `NODE_EXTRA_CA_CERTS=/path/to/ca.crt`. Never turn certificate checks off.

To renew, replace both files, then run `docker compose restart dwarpal`.

## Ingest token

Laptops authenticate with one write-only bearer token. It can submit telemetry and nothing else. Dwarpal stores only its SHA-256 hash.

- `token create` prints the token (`dwp_…`) once, and fails if a token already exists.
- `token rotate` replaces it. The old token stops working at once, so update the managed-settings file right after rotating. Telemetry from laptops still on the old token is rejected (401) until they get the new file.
- A solo install keeps the token in `ingest-token` next to `dwarpal.yaml`; `token rotate` updates that file too. Restart Claude Code afterwards: a running session caches the headers helper's output (about 29 minutes by default) and keeps sending the old token until then.

## Turn on telemetry on laptops

Claude Code reads exporter, endpoint and header settings from managed settings and from the user's `~/.claude/settings.json` (an `env` block and `otelHeadersHelper`), and ignores them in project settings. Claude Code's monitoring documentation says: "Claude Code ignores the OpenTelemetry exporter variables in a repository's `.claude/settings.json` and `.claude/settings.local.json`... Set them in managed settings, or have each developer set them in their shell or `~/.claude/settings.json`." A spike confirmed the user-level path with Claude Code 2.1.337 (`docs/superpowers/notes/2026-12-09-otlp-user-settings-spike.md`). For a team, ship them through managed settings so every laptop gets them; a solo developer uses `dwarpal setup` (`init`, then `client setup`), which writes the user-level settings. Ship this file through MDM to a pilot group first:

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
- If you already ship a managed-settings file, add these `env` keys to it; there is only one file per machine. At export time, pass that file as `--company-file`.
- Later, `export` writes a full `company/managed-settings.json`. It holds this telemetry block, the header too with `--ingest-token-file`, plus floor rules and the deny list. It replaces this snippet.

**MDM paths:**

| OS | Path |
|---|---|
| macOS | `/Library/Application Support/ClaudeCode/managed-settings.json` |
| Linux | `/etc/claude-code/managed-settings.json` |
| Windows | `C:\Program Files\ClaudeCode\managed-settings.json` |

Server-managed settings outrank file and MDM managed settings. Where your organization uses server-managed settings, this file is ignored.

### One developer on one machine

`dwarpal client setup` merges the same telemetry `env` keys, minus the header, plus `otelHeadersHelper` into `~/.claude/settings.json`, after showing a diff and asking (`--yes` skips the question and is required without a terminal; `--dry-run` only prints the diff). Claude Code runs the helper (`dwarpal client token`) and sends what it prints as the `Authorization` header, so the token never sits in `settings.json`. The README has the [quick start](../README.md#solo-native).

- **Backup.** The first write keeps the original as a `0600` copy, `claude-settings.backup` (or an empty `claude-settings.created` marker when the file did not exist), in the directory of `dwarpal.yaml`. `client undo` restores it and removes it. The copy can hold secrets, so keep the config directory private and out of any repository. It is made with a hard link; on a filesystem without hard links `client setup` fails and does not change `settings.json`.
- **Binary path.** The helper command and the service unit both hold the absolute path of the binary and of `dwarpal.yaml`. After moving or upgrading the binary, run `dwarpal client setup` (and, if you use the service, stop it with the command `service install` printed, run `dwarpal service uninstall`, run `dwarpal service install`, then run the start command it prints) again. On macOS the old job stays loaded until the printed `launchctl bootout` command runs. `dwarpal doctor` warns when the helper differs.
- **Service.** `dwarpal service install` writes `~/Library/LaunchAgents/io.github.pramodtkodag.dwarpal.plist` (macOS) or `dwarpal.service` under `$XDG_CONFIG_HOME/systemd/user` or `~/.config/systemd/user` (Linux). It never enables or starts anything; it prints the command to run. It refuses to run as root and to overwrite a unit that differs from the one it would write; run `dwarpal service uninstall` first. Stop the service with the printed command before `dwarpal service uninstall`. It refuses on Windows.
- **Static header.** A static `OTEL_EXPORTER_OTLP_HEADERS` in the settings `env` can override the helper. `client setup` and `doctor` warn about it; remove it. In the spike the helper won against a static header set through `--settings`, but precedence between the two in the same settings file was not tested, and a shell variable is not checked.
- **Rotate, restart, outage.** After `token rotate`, restart Claude Code (see [Ingest token](#ingest-token)). Start `dwarpal serve` before `claude`: with the receiver down Claude Code still works, but events sent meanwhile are dropped, not queued.
- **Doctor.** `dwarpal doctor` writes no data and changes nothing. While the server is stopped, SQLite may create its own `0600` `-wal` and `-shm` files next to the databases. Errors about the config file can name its path.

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
- [ ] Within a day, check `docker compose logs dwarpal`. Ingest requests should succeed. 401 means a wrong or missing token header. 421 means the request's `Host` is not `public_url`'s hostname (or `public_url` is empty); 403 means the request carried an `Origin` header (see [Host and Origin rules](#tls-certificates)). TLS errors on laptops mean they don't trust the certificate.

After one to two weeks:

- [ ] Run `suggest` and `replay`, and review the report with the team lead.
- [ ] Check out the team's repos on the server host, then run `export` (with `--company-file` if you already ship a managed-settings file).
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
sudo install -d -m 0700 /var/backups/dwarpal
sudo tar -C "$VOLUME_DIR" -czpf "/var/backups/dwarpal/dwarpal-$(date +%F).tar.gz" .
sudo docker compose start dwarpal
```

`-p` keeps uid 65532 and the `0700`/`0600` modes, which Dwarpal checks at startup.

To restore, set aside the current data instead of deleting it, then unpack the backup:

```sh
cd /opt/dwarpal
VOLUME_DIR="$(sudo docker volume inspect --format '{{ .Mountpoint }}' "$(basename "$PWD")_dwarpal-data")"
sudo docker compose stop dwarpal
sudo mv "$VOLUME_DIR" "$VOLUME_DIR.before-restore-$(date +%s)"
sudo install -d -o 65532 -g 65532 -m 0700 "$VOLUME_DIR"
sudo tar -C "$VOLUME_DIR" -xzpf /var/backups/dwarpal/dwarpal-YYYY-MM-DD.tar.gz --same-owner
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

4. Note the current pin (`cat /opt/dwarpal/.env`); you need it to roll back. Then verify the new image by digest and point `DWARPAL_IMAGE` at it, the same way as install step 2, with `X.Y.Z` (no `v`) in the image tag. Continue to step 5 only if the chain finishes and `gh` printed `✓ Verification succeeded!`:

   ```sh
   DIGEST="$(sudo docker buildx imagetools inspect ghcr.io/pramodtkodag/dwarpal:X.Y.Z --format '{{json .Manifest}}' | jq -r .digest)"
   printf '%s\n' "$DIGEST" | grep -Eq '^sha256:[0-9a-f]{64}$' \
     && gh attestation verify "oci://ghcr.io/pramodtkodag/dwarpal@$DIGEST" --repo PramodTKodag/dwarpal \
          --cert-identity "https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/vX.Y.Z" \
     && printf 'DWARPAL_IMAGE=ghcr.io/pramodtkodag/dwarpal:X.Y.Z@%s\n' "$DIGEST" | sudo tee /opt/dwarpal/.env
   ```

   As in install step 2, `tee` replaces the whole file; edit the line instead if `.env` holds other settings such as `DWARPAL_PORT`.
5. Run `cd /opt/dwarpal && sudo docker compose pull && sudo docker compose up -d --no-build`. Database migrations run at startup.
6. Run `sudo docker compose run --rm dwarpal version`, `sudo docker compose ps` and `sudo docker compose exec dwarpal /dwarpal healthcheck`. The service should be `(healthy)`, and the health check should exit 0.

Migrations are forward-only. To roll back, restore the backup taken before the upgrade, check out the old tag in `/opt/dwarpal` (`sudo git -C /opt/dwarpal checkout vOLD`), put the old `DWARPAL_IMAGE` line (with its digest) back in `/opt/dwarpal/.env`, then run `sudo docker compose up -d --no-build`.

## Retention

- A daily job in `serve` deletes tool-call rows older than `retention_days` (default 90, minimum 1).
- Keep `retention_days` at or above `learn.window_days`, or learning sees less history than the window asks for.
- Retention applies to `events.db`. `state.db` keeps suggestion, replay and export history for drift detection.
- SQLite reuses freed space, so the database file doesn't shrink after deletes; it stops growing once retention is in steady state.
- Old `export-*` folders are yours to keep or delete.

## Verify a release

Each release is built by `.github/workflows/release.yml`. It runs only for semver tags (`vX.Y.Z`, or `vX.Y.Z-rc.1` for a pre-release) that point at a commit on `main`. A release ships:

- `dwarpal_<version>_<os>_<arch>.tar.gz` archives (`.zip` on Windows).
- `checksums.txt`, signed keylessly with cosign: `checksums.txt.sigstore.json`. Verifying the bundle needs cosign v3 or later.
- A syft SBOM per archive (`<archive>.sbom.json`).
- GitHub artifact attestations for the archives and SBOMs.
- An image, `ghcr.io/pramodtkodag/dwarpal:X.Y.Z` (no `v`), whose digest is attested in GitHub. buildx also attaches an SBOM and provenance to it.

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

# 3. GitHub attests the archive was built by this repo's release workflow for this tag.
gh attestation verify "dwarpal_${VERSION}_linux_amd64.tar.gz" --repo PramodTKodag/dwarpal \
  --cert-identity "https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/v$VERSION"

# 4. Same for the container image.
gh attestation verify "oci://ghcr.io/pramodtkodag/dwarpal:$VERSION" --repo PramodTKodag/dwarpal \
  --cert-identity "https://github.com/PramodTKodag/dwarpal/.github/workflows/release.yml@refs/tags/v$VERSION"
```

Expected:
1. `Verified OK`.
2. `dwarpal_<version>_linux_amd64.tar.gz: OK`.
3. `✓ Verification succeeded!`.
4. `✓ Verification succeeded!`.

Stop if any check fails. To install the image you verified, pin its digest as in [install step 2](#2-use-the-published-verified-image).

## Release maintainers

The release workflow has three jobs, run in order: `test`, then `image`, then `binaries`. Only `binaries` creates the GitHub release. A failure in `test` publishes nothing; a failure in `binaries` leaves the image and its attestation already published in ghcr.io.

If `binaries` fails after `image` pushed the image:

1. Open the failed run on the Actions tab and choose "Re-run failed jobs". Do not re-run all jobs: that would build and push the image again.
2. If the failed run already uploaded some assets, there is a partial GitHub release for the tag. Delete that release first (the tag stays), and only after confirming no consumer has pinned it: `gh release delete vX.Y.Z --repo PramodTKodag/dwarpal`. Then re-run the failed jobs.
3. Archives are not reproducible across reruns, so the new `checksums.txt`, archives and SBOMs differ from any partial upload. Tell anyone who downloaded files from the partial release to fetch them again and verify.

If the `image` job fails after pushing but before or during "Attest image", re-running it pushes the image again and may produce a new digest. Check which digest the release should carry, verify it with `gh attestation verify`, and tell consumers who pinned the earlier digest.

The BuildKit and SBOM-generator images in `release.yml` are pinned by digest, and Dependabot does not update them. Refresh them by hand with `docker buildx imagetools inspect moby/buildkit:buildx-stable-1` and `docker buildx imagetools inspect docker/buildkit-syft-scanner:stable-1`, then update the digests in the workflow through a pull request.
