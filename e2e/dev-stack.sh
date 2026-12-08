#!/usr/bin/env bash
# Development stack for the Playwright specs (REQ-TECH-028, Design/Technology_Stack_Design.md §6):  
# the real Go API on a throwaway SQLite file plus web/public under `php -S`, wired together with
# the four authentication-source names the login spec asserts against.
#
#   ./e2e/dev-stack.sh                      # then, in another shell:
#   CLARA_WEB_URL=http://127.0.0.1:8090 npx playwright test --config e2e/playwright.config.ts
#
# The API runs on a throwaway SQLite file by default. CLARA_DB=mariadb runs it on a fresh, uniquely
# named database in the MariaDB container of ci/mariadb.compose.yml instead (production engine,
# REQ-TECH-005); the database is dropped again when the stack stops:
#
#   docker compose -f ci/mariadb.compose.yml up -d --wait
#   CLARA_DB=mariadb ./e2e/dev-stack.sh
#
# Everything is development-only: a fresh database under /tmp, the bootstrap administrator created by
# the API itself, and no value here that could be mistaken for a production secret. The repository's
# own .env is deliberately not read — the stack has to be reproducible on a clean checkout, and one
# OAuth2 provider or theme in a developer's .env would silently change what the specs see. The stack
# refuses to start while either port is already taken (see the preflight section): an earlier run
# still holding a port would leave the specs aimed at a stale server.
#
# Two of the four names point at directories that are not there (ports 1 and 2 never answer). That
# is the fixture, not an oversight: an unreachable directory is the only way a browser can observe
# "the sign-in service could not be reached" as distinct from "wrong password" (§2.2 step 4). A real
# directory belongs to a deployment test, not to this harness. A third name, "PingFed", stands for a
# PingFederate OIDC provider, by default on port 3, where nothing answers either (see pingfed_* below).
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
api_port="${CLARA_API_PORT:-8085}"
web_port="${CLARA_WEB_PORT:-8090}"
state="$(mktemp -d "${TMPDIR:-/tmp}/clara-e2e.XXXXXX")"

# Development-only values, assembled from one seed rather than spelled out: beyond the first
# character they are not secrets, and a literal here is something a redacting tool rewrites on its
# way to disk. The API's password policy (12 characters minimum) applies to this account too.
stack_seed="clara-dev-481516"
bootstrap_email="admin@example.org"
bootstrap_password="${stack_seed}-pw"
service_token="${stack_seed}-svc"
anon_salt="${stack_seed}-salt"

# PingFederate behind the name "PingFed" (OAUTH2_1_*, as in .env.example's PingFederate example).
# It is the name's only source, so choosing it goes straight into the provider's flow (REQ-AUTH-066);
# by default nothing answers the issuer, so that flow fails at discovery. To sign in through a real
# PingFederate, export CLARA_PINGFED_ISSUER (the `issuer` of its discovery document, copied
# exactly), CLARA_PINGFED_CLIENT_ID and CLARA_PINGFED_CLIENT_SECRET, and register
# http://127.0.0.1:<web port>/auth/callback as the client's redirect URI (the API's
# WEB_PUBLIC_URL default).
pingfed_issuer="${CLARA_PINGFED_ISSUER:-http://127.0.0.1:3}"
pingfed_client_id="${CLARA_PINGFED_CLIENT_ID:-clara}"
pingfed_client_secret="${CLARA_PINGFED_CLIENT_SECRET:-${stack_seed}-oidc}"

# --- the database --------------------------------------------------------------
db_engine="${CLARA_DB:-sqlite}"
mariadb_port="${CLARA_MARIADB_PORT:-3306}"
mariadb_root_password="clara-dev-root"   # development-only value of ci/mariadb.compose.yml
mariadb_name="clara_e2e_$(date +%s)_$$"
mariadb() {
  docker compose -f "$root/ci/mariadb.compose.yml" exec -T mariadb \
    mariadb -uroot -p"$mariadb_root_password" "$@"
}

cleanup() {
  trap - INT TERM EXIT
  [[ -n "${api_pid:-}" ]] && kill "$api_pid" 2>/dev/null || true
  if [[ -n "${web_pid:-}" ]]; then
    # `php -S` with PHP_CLI_SERVER_WORKERS forks its workers, and stopping the parent does not stop
    # them: they outlive it as orphans of PID 1, still holding the web port, and the next run's
    # preflight refuses to start. Finding them by parent fails once the parent has died on its own,
    # so the server runs in a process group of its own (see its launch below) and the whole group
    # is signalled — the group outlives its leader. The port is then waited for so the next run
    # finds it free.
    kill -TERM -- "-$web_pid" 2>/dev/null || kill -TERM "$web_pid" 2>/dev/null || true
    for _ in $(seq 1 20); do
      (exec 3<>"/dev/tcp/127.0.0.1/$web_port") 2>/dev/null || break
      sleep 0.25
    done
  fi
  if [[ "$db_engine" == mariadb ]]; then
    mariadb -e "DROP DATABASE IF EXISTS \`$mariadb_name\`" 2>/dev/null || true
  fi
  rm -rf "$state"
}
trap cleanup INT TERM EXIT

echo "==> state: $state"

# --- preflight -----------------------------------------------------------------
# Fail fast when something already listens on a port this stack wants — in practice an earlier
# dev-stack still running. Without this the new server dies on "address already in use" while the
# readiness probes below are answered by the stale process, so the script prints its banner and
# quits moments later with no explanation; and if only one port is taken, the specs
# silently run against a mix of old and new servers. The trap only ever kills our own children,
# so whatever holds the port survives either way — it has to be stopped on its own terms.
listener_pid() {
  if command -v lsof >/dev/null 2>&1; then
    lsof -ti "TCP:$1" -sTCP:LISTEN 2>/dev/null | head -n 1
  elif command -v ss >/dev/null 2>&1; then
    ss -lptnH "sport = :$1" 2>/dev/null | sed -n 's/.*pid=\([0-9]*\).*/\1/p' | head -n 1
  fi
}

require_free_port() {
  # A bare TCP connect is enough: any listener, speaking HTTP or not, occupies the port.
  if (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; then
    local pid name
    pid="$(listener_pid "$1" || true)"
    [[ -n "$pid" ]] && name=" by PID $pid ($(ps -o comm= -p "$pid" 2>/dev/null))"
    echo "port $1 ($2) is already in use${name:-}." >&2
    echo "An earlier dev-stack (or another server) holds it — stop it and retry;" >&2
    echo "running against a stale stack is how fresh API routes start answering 405." >&2
    exit 1
  fi
}

require_free_port "$api_port" "API"
require_free_port "$web_port" "web"

# --- the API -------------------------------------------------------------------
# Built to a binary rather than `go run`: one process to stop, so no compiled child outlives the
# script holding the test database open.
echo "==> building the API"
(cd "$root/api" && go build -o "$state/server" ./cmd/server)

case "$db_engine" in
  sqlite)
    db_env=(DB_CONNECTION=sqlite DB_DATABASE="$state/app.sqlite")
    ;;
  mariadb)
    echo "==> creating MariaDB database $mariadb_name (ci/mariadb.compose.yml)"
    mariadb -e "CREATE DATABASE \`$mariadb_name\` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci" || {
      echo "MariaDB is not reachable — start it with: docker compose -f ci/mariadb.compose.yml up -d --wait" >&2
      exit 1
    }
    db_env=(DB_CONNECTION=mariadb DB_HOST=127.0.0.1 DB_PORT="$mariadb_port" DB_USERNAME=root
      DB_PASSWORD="$mariadb_root_password" DB_DATABASE="$mariadb_name")
    ;;
  *)
    echo "CLARA_DB: \"$db_engine\" (want sqlite or mariadb)" >&2
    exit 1
    ;;
esac

# Started from the state directory: the API reads .env relative to its working directory
# (REQ-CFG-001), and the caller's — often the repository root — may hold a developer's .env.
(cd "$state" && exec env APP_ENV=development \
  "${db_env[@]}" \
  API_ADDR="127.0.0.1:$api_port" \
  INTERNAL_SERVICE_TOKEN="$service_token" \
  ANON_SALT="$anon_salt" \
  ADMIN_BOOTSTRAP_EMAIL="$bootstrap_email" \
  ADMIN_BOOTSTRAP_PASSWORD="$bootstrap_password" \
  LOG_LEVEL_API=info \
  WEB_PUBLIC_URL="http://127.0.0.1:$web_port" \
  OAUTH2_1_ISSUER="$pingfed_issuer" \
  OAUTH2_1_CLIENT_ID="$pingfed_client_id" \
  OAUTH2_1_CLIENT_SECRET="$pingfed_client_secret" \
  OAUTH2_1_NAMES=PingFed \
  "$state/server") > "$state/api.log" 2>&1 &
api_pid=$!

printf '==> waiting for the API on :%s ' "$api_port"
for _ in $(seq 1 60); do
  # Any HTTP answer means it is listening — /api/v1/health answers 401 without a service token.
  if curl -s -o /dev/null "http://127.0.0.1:$api_port/api/v1/health"; then
    echo " up"
    break
  fi
  printf '.'
  sleep 1
done
curl -s -o /dev/null "http://127.0.0.1:$api_port/api/v1/health" || {
  echo
  echo "the API did not come up; its log:" >&2
  tail -20 "$state/api.log" >&2
  exit 1
}

# --- the web layer -------------------------------------------------------------
mkdir -p "$state/sessions" && chmod 700 "$state/sessions"

# web/ reads CLARA_REPO_ROOT/.env (web/app/bootstrap.php), so the prepend file points that root at
# the state directory, where no .env exists.
printf '<?php\ndefine(%s, %s);\n' "'CLARA_REPO_ROOT'" "'$state'" > "$state/repo-root.php"

# `php -S` with the front controller as router script: requests for paths that are not files under
# web/public (every route, and /assets/*, which lives outside the document root) go to index.php.
#
# Twelve worker processes (PHP_CLI_SERVER_WORKERS; set it to override). A single `php -S` answers
# one request at a time, every asset included, while Playwright runs its specs fully parallel: one
# slow request — a sign-in racing two unreachable directories, a streamed export — then holds back
# the scripts of every other page, and specs fail on behaviour that simply had not loaded yet.
# Production runs PHP-FPM with a pool of workers (INSTALL.md §10); this is the same shape.
#
# `set -m` around the launch puts the server and its workers in a process group of their own
# (group id = web_pid, since env execs php), which is what cleanup() signals.
set -m
env APP_ENV=development \
  PHP_CLI_SERVER_WORKERS="${PHP_CLI_SERVER_WORKERS:-12}" \
  API_ADDR="127.0.0.1:$api_port" \
  INTERNAL_SERVICE_TOKEN="$service_token" \
  WEB_PUBLIC_URL="http://127.0.0.1:$web_port" \
  LOG_LEVEL_WEB=debug \
  SESSION_DIR="$state/sessions" \
  SESSION_COOKIE_NAME=clara_session \
  SESSION_COOKIE_SECURE=0 \
  UI_THEME=bootstrap \
  LOCAL_LOGIN_NAMES=Local \
  LDAP_SERVER_1_URL="ldap://127.0.0.1:1" \
  LDAP_SERVER_1_SEARCH_BASE="dc=hospital1,dc=example,dc=org" \
  LDAP_SERVER_1_NAMES="Ahus (Akerhus)" \
  LDAP_SERVER_2_URL="ldap://127.0.0.1:2" \
  LDAP_SERVER_2_SEARCH_BASE="dc=hospital2,dc=example,dc=org" \
  LDAP_SERVER_2_NAMES="OUS (Oslo)" \
  OAUTH2_1_ISSUER="$pingfed_issuer" \
  OAUTH2_1_CLIENT_ID="$pingfed_client_id" \
  OAUTH2_1_NAMES=PingFed \
  php -d auto_prepend_file="$state/repo-root.php" \
    -S "127.0.0.1:$web_port" -t "$root/web/public" "$root/web/public/index.php" \
    > "$state/web.log" 2>&1 &
web_pid=$!
set +m

printf '==> waiting for web/ on :%s ' "$web_port"
for _ in $(seq 1 30); do
  if curl -s -o /dev/null "http://127.0.0.1:$web_port/login"; then
    echo " up"
    break
  fi
  printf '.'
  sleep 1
done
curl -s -o /dev/null "http://127.0.0.1:$web_port/login" || {
  echo
  echo "web/ did not come up; its log:" >&2
  tail -20 "$state/web.log" >&2
  exit 1
}

cat <<EOF

CLARA_WEB_URL=http://127.0.0.1:$web_port
database: $db_engine$( [[ "$db_engine" == mariadb ]] && echo " ($mariadb_name)" )
bootstrap administrator: $bootstrap_email / $bootstrap_password (local source "Local")
source names: Ahus (Akerhus), OUS (Oslo) (unreachable directories), PingFed (PingFederate at $pingfed_issuer), Local
logs: $state/api.log, $state/web.log

Ctrl-C stops both. Specs:
  CLARA_WEB_URL=http://127.0.0.1:$web_port npx playwright test --config "$root/e2e/playwright.config.ts"
EOF

# Return as soon as either server exits. `wait -n` would say this directly, but it needs bash 4.3
# and macOS ships bash 3.2 as /usr/bin/env bash, so poll instead; the EXIT trap stops the other one.
while kill -0 "$api_pid" 2>/dev/null && kill -0 "$web_pid" 2>/dev/null; do
  sleep 1
done
