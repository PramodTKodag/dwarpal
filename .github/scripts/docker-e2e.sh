#!/bin/sh
# Guard file (ADR 0013, ADR 0017). Container end-to-end test for ingest, run by `make docker-e2e`
# and the CI job `check`. It uses only its own temp dir and a uniquely named Compose project,
# whose volume it removes on exit. It tests the locally built $DWARPAL_IMAGE and never pulls it.
# It also runs suggest -> replay -> export in the image with the repos mounted read-only and a
# host --out folder mounted at /out, then checks the export tree on the host.
#
# The container listens with TLS on ":4318", the shape operators must use: plain HTTP is allowed
# only on loopback, and in-container loopback is unreachable from the host. So this test
# generates a throwaway certificate, reaches the server from the host over verified TLS and lets
# `dwarpal healthcheck` verify the same certificate inside the container.
set -eu

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
DWARPAL_IMAGE="${DWARPAL_IMAGE:-ghcr.io/pramodtkodag/dwarpal:dev}"
# Off the OTLP default 4318, which a developer's own collector often holds.
DWARPAL_PORT="${DWARPAL_PORT:-14318}"
export DWARPAL_IMAGE DWARPAL_PORT
WORK="$(mktemp -d)"
PROJECT="dwarpal-e2e-$$"
URL="https://127.0.0.1:$DWARPAL_PORT"

compose() {
	docker compose -p "$PROJECT" -f "$ROOT/compose.yaml" --project-directory "$WORK" "$@"
}
# On Linux, files the container writes into bind mounts belong to UID 65532; read and remove them
# through sudo. Docker Desktop maps them to the host user.
SUDO=""
if [ "$(uname -s)" = Linux ] && [ "$(id -u)" != 0 ]; then
	SUDO="sudo -n"
fi
cleanup() {
	compose down --volumes --remove-orphans >/dev/null 2>&1 || true
	$SUDO rm -rf "$WORK"
}
trap cleanup EXIT
fail() {
	echo "docker-e2e: FAIL: $*" >&2
	compose logs dwarpal >&2 || true
	exit 1
}

echo "docker-e2e: version"
docker run --rm "$DWARPAL_IMAGE" version | grep -Eq '^dwarpal [^ ]+ \([^ ]+, [^ ]+\)$' || fail "version line"

echo "docker-e2e: throwaway TLS certificate and config"
mkdir "$WORK/tls"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 \
	-subj "/CN=dwarpal-e2e" -addext "subjectAltName=DNS:localhost,IP:127.0.0.1" \
	-keyout "$WORK/tls/key.pem" -out "$WORK/tls/cert.pem" 2>/dev/null
# Throwaway key: world-readable so the container's nonroot user (65532) can read the bind mount.
chmod 0644 "$WORK/tls/key.pem" "$WORK/tls/cert.pem"
cat > "$WORK/dwarpal.yaml" <<'YAML'
listen: ":4318"
data_dir: /var/lib/dwarpal
tls:
  cert_file: /etc/dwarpal/tls/cert.pem
  key_file: /etc/dwarpal/tls/key.pem
YAML
chmod 0644 "$WORK/dwarpal.yaml"

echo "docker-e2e: token create"
TOKEN="$(compose run --rm --pull never -T dwarpal token create)"
echo "$TOKEN" | grep -Eq '^dwp_[A-Za-z0-9_-]{43}$' || fail "token format"

echo "docker-e2e: serve until healthy"
compose up -d --no-build --pull never --wait --wait-timeout 90 || fail "container did not become healthy"
CONTAINER="$(compose ps -q dwarpal)"
[ "$(docker inspect -f '{{.State.Health.Status}}' "$CONTAINER")" = healthy ] || fail "health status"
compose exec -T dwarpal /dwarpal healthcheck || fail "manual healthcheck via exec"
[ "$(curl -sS --cacert "$WORK/tls/cert.pem" "$URL/healthz")" = ok ] || fail "GET /healthz"

post() {
	curl -sS -o /dev/null -w '%{http_code}' --cacert "$WORK/tls/cert.pem" \
		-H "Authorization: Bearer $1" -H 'Content-Type: application/json' \
		--data-binary "@$ROOT/testdata/traces/claude_code_tool_events.json" "$URL/v1/logs"
}
echo "docker-e2e: ingest"
[ "$(post "$TOKEN")" = 200 ] || fail "POST with token"
[ "$(post dwp_wrong)" = 401 ] || fail "POST with wrong token"
if compose logs dwarpal 2>&1 | grep -qF "$TOKEN"; then fail "token in logs"; fi

echo "docker-e2e: stored rows"
compose stop dwarpal >/dev/null
compose cp dwarpal:/var/lib/dwarpal "$WORK/data" >/dev/null
python3 -I - "$WORK/data/events.db" <<'PY' || fail "stored rows"
import sqlite3, sys
rows = sqlite3.connect(sys.argv[1]).execute(
    "SELECT tool_use_id, tool_name, repo, repo_path, decision, decision_source"
    " FROM tool_calls ORDER BY tool_use_id").fetchall()
want = [
    ("toolu_01", "Bash", "github.com/acme/frontend", "", "accept", "user_temporary"),
    ("toolu_02", "Edit", "github.com/acme/frontend", "src/app.ts", "accept", "config"),
    ("toolu_03", "Read", "github.com/acme/frontend", "", "reject", "user_reject"),
]
if rows != want:
    sys.exit(f"got {rows}")
PY

echo "docker-e2e: export flow config and telemetry"
cat >> "$WORK/dwarpal.yaml" <<YAML
public_url: "https://localhost:$DWARPAL_PORT"
learn:
  min_developers: 2
  min_calls: 4
YAML
# Fresh timestamps: learning only reads the last window_days.
NOW_NS="$(date +%s)000000000"
{
	printf '{"resourceLogs":['
	sep=""
	for dev in 1 2 3; do
		printf '%s{"resource":{"attributes":[{"key":"user.email","value":{"stringValue":"dev%s@acme.example"}},{"key":"vcs.repository.url.full","value":{"stringValue":"git@github.com:acme/frontend.git"}}]},"scopeLogs":[{"scope":{"name":"com.anthropic.claude_code.events"},"logRecords":[' "$sep" "$dev"
		rsep=""
		for n in 1 2 3 4; do
			printf '%s{"timeUnixNano":"%s","attributes":[{"key":"event.name","value":{"stringValue":"tool_decision"}},{"key":"session.id","value":{"stringValue":"sess-export-%s"}},{"key":"tool_use_id","value":{"stringValue":"toolu_export_%s_%s"}},{"key":"tool_name","value":{"stringValue":"Bash"}},{"key":"decision","value":{"stringValue":"accept"}},{"key":"source","value":{"stringValue":"user_temporary"}},{"key":"tool_parameters","value":{"stringValue":"{\\"full_command\\":\\"npm test --ci\\"}"}}]}' "$rsep" "$NOW_NS" "$dev" "$dev" "$n"
			rsep=","
		done
		printf ']}]}'
		sep=","
	done
	printf ']}'
} > "$WORK/export-trace.json"
compose up -d --no-build --pull never --wait --wait-timeout 90 || fail "container did not become healthy again"
[ "$(curl -sS -o /dev/null -w '%{http_code}' --cacert "$WORK/tls/cert.pem" \
	-H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
	--data-binary "@$WORK/export-trace.json" "$URL/v1/logs")" = 200 ] || fail "POST export telemetry"
compose stop dwarpal >/dev/null

echo "docker-e2e: repos (read-only) and --out"
mkdir -p "$WORK/repos/frontend/.git" "$WORK/repos/frontend/.claude" "$WORK/out"
printf '[remote "origin"]\n\turl = git@github.com:acme/frontend.git\n' > "$WORK/repos/frontend/.git/config"
printf '{"permissions": {"allow": ["Bash(make build *)"]}}\n' > "$WORK/repos/frontend/.claude/settings.json"
chmod -R a+rX "$WORK/repos"
# Throwaway: the container user (65532) must write here; export keeps the folder's mode.
chmod 0777 "$WORK/out"
printf '%s\n' "$TOKEN" > "$WORK/ingest-token"
chmod 0644 "$WORK/ingest-token"
job() {
	compose run --rm --no-deps --pull never -T \
		-v "$WORK/repos:/repos:ro" -v "$WORK/out:/out" -v "$WORK/ingest-token:/ingest-token:ro" \
		dwarpal "$@"
}

echo "docker-e2e: suggest"
job suggest --repos /repos >/dev/null || fail "suggest"

echo "docker-e2e: export before replay exits 2"
status=0
job export --repos /repos --out /out >/dev/null 2>&1 || status=$?
[ "$status" = 2 ] || fail "export before replay exited $status, want 2"

echo "docker-e2e: replay"
REPLAY="$(job replay --repos /repos)" || fail "replay exited non-zero"
printf '%s\n' "$REPLAY" | grep -qx 'Result: PASSED' || fail "replay did not pass"

echo "docker-e2e: export"
job export --repos /repos --out /out --ingest-token-file /ingest-token >/dev/null || fail "export"

echo "docker-e2e: export tree on the host"
ENTRIES="$($SUDO find "$WORK/out" -mindepth 1 -maxdepth 1)"
[ "$(printf '%s\n' "$ENTRIES" | wc -l | tr -d ' ')" = 1 ] || fail "want one folder in --out, got: $ENTRIES"
case "$(basename "$ENTRIES")" in
export-[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]T[0-9][0-9][0-9][0-9][0-9][0-9]Z) ;;
*) fail "unexpected entry in --out: $ENTRIES" ;;
esac
REPO_FILE="$ENTRIES/repos/github.com/acme/frontend/.claude/settings.json"
for f in company/managed-settings.json diff.patch report.md; do
	$SUDO test -f "$ENTRIES/$f" || fail "missing $f"
done
$SUDO test -f "$REPO_FILE" || fail "missing repo settings file"
$SUDO grep -qF "Authorization=Bearer $TOKEN" "$ENTRIES/company/managed-settings.json" || fail "company file lacks the ingest header"
if $SUDO grep -qF "$TOKEN" "$ENTRIES/diff.patch"; then fail "token in diff.patch"; fi
$SUDO grep -qF '"Bash(make build *)"' "$REPO_FILE" || fail "human rule dropped from repo file"
$SUDO grep -qF '"Bash(npm test' "$REPO_FILE" || fail "learned npm test rule missing from repo file"
$SUDO grep -qF 'Docker Compose: `docker compose run' "$ENTRIES/report.md" || fail "report.md lacks the compose invocation"
echo "docker-e2e: PASS"
