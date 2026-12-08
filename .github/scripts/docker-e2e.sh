#!/bin/sh
# Guard file (ADR 0013, ADR 0017). Container end-to-end test for ingest, run by `make docker-e2e`
# and the CI job `check`. It uses only its own temp dir and a uniquely named Compose project,
# whose volume it removes on exit. It tests the locally built $DWARPAL_IMAGE and never pulls it.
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
cleanup() {
	compose down --volumes --remove-orphans >/dev/null 2>&1 || true
	rm -rf "$WORK"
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
echo "docker-e2e: PASS"
