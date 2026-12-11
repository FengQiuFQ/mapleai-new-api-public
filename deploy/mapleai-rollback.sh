#!/usr/bin/env bash
# Restore one explicit SQLite release point; also sourced by mapleai-release.sh.
set +x
set -euo pipefail
umask 077

release_error() { printf '%s\n' "$1" >&2; return 1; }

release_postgres_requested() {
  [[ -z ${MAPLEAI_POSTGRES_CONTAINER:-} ]] || return 0
  if docker inspect new-api --format '{{.State.Running}}' >/dev/null 2>&1; then
    docker inspect new-api 2>/dev/null | python3 -c 'import json,sys; env=dict(v.split("=",1) for v in json.load(sys.stdin)[0]["Config"]["Env"]); sys.exit(0 if env.get("SQL_DSN", "").startswith(("postgres://", "postgresql://")) else 1)' 2>/dev/null
    return $?
  fi
  [[ -e ${MAPLEAI_POSTGRES_CONFIG:-/opt/new-api-postgres/deploy.env} ]] && release_is_stopped
}

release_init() {
  APP=$(realpath -e "${MAPLEAI_APP:-/opt/new-api}" 2>/dev/null) || { release_error 'Deployment directory is unavailable.'; return 1; }
  STATE=${MAPLEAI_STATE:-/opt/new-api-deploy/releases}
  [[ ! -L "$STATE" ]] || release_error 'Release state must be a real directory.'
  mkdir -p "$STATE" 2>/dev/null || { release_error 'Release state is unavailable.'; return 1; }
  STATE=$(realpath -e "$STATE")
  chmod 700 "$STATE"
  DB="$APP/data/one-api.db"
  [[ $APP != *"'"* && $STATE != *"'"* && $APP != *$'\n'* && $STATE != *$'\n'* ]] || { release_error 'Deployment paths require a plain absolute directory.'; return 1; }
  [[ -f "$DB" && ! -L "$DB" && -f "$APP/compose.yml" && ! -L "$APP/compose.yml" ]] || release_error 'Existing SQLite deployment is required.'
  mkdir "$STATE/.lock" 2>/dev/null || release_error 'Another release or rollback holds the lock.'
  LOCKED=1
}

release_unlock() { if [[ ${LOCKED:-0} == 1 ]]; then rmdir "$STATE/.lock"; fi; }
release_compose() { docker compose --project-directory "$APP" -f "$APP/compose.yml" "$@"; }
release_stop_app() {
  local timeout
  # Absence is a valid stopped state after an interrupted replacement. A
  # failed inspect is not proof of absence; confirm it with Docker's inventory.
  if ! docker inspect new-api --format '{{.State.Running}}' >/dev/null 2>&1; then
    release_is_stopped || { release_error 'Application container state is unknown.'; return 1; }
    return 0
  fi
  # Read the running image's effective environment, including rollback stops.
  # HTTP drain and the subsequent writer cleanup each get the configured budget.
  timeout=$(docker inspect new-api | python3 -c '
import json,sys
try:
 env=dict(v.split("=",1) for v in json.load(sys.stdin)[0]["Config"]["Env"])
 seconds=int(env.get("SHUTDOWN_TIMEOUT_SECONDS") or "120")
 print(2*max(0,seconds)+15)
except (ValueError,KeyError,IndexError,TypeError):
 sys.exit(1)
') || { release_error 'Application shutdown budget could not be validated.'; return 1; }
  [[ $timeout =~ ^[0-9]+$ ]] || { release_error 'Application shutdown budget is invalid.'; return 1; }
  release_compose stop --timeout "$timeout" new-api
}
release_health() {
  local attempt response allow_legacy=${1:-false}
  for ((attempt=0; attempt<${MAPLEAI_HEALTH_ATTEMPTS:-40}; attempt++)); do
    if response=$(docker exec new-api wget -S -q -T 3 -O - http://127.0.0.1:3000/api/readyz 2>&1) && grep -Eq '"success"[[:space:]]*:[[:space:]]*true' <<< "$response"; then return 0; fi
    # Previous production images predate readyz. Never fall back on a 503 or a
    # network failure; only an explicit missing route permits legacy rollback.
    if [[ $allow_legacy == true ]] && grep -Eq '^[[:space:]]*HTTP/[0-9.]+[[:space:]]+404([[:space:]]|$)' <<< "$response"; then
      if [[ -n ${PG_CONTAINER:-} ]]; then
        timeout 3 docker exec --user postgres "$PG_CONTAINER" psql -X --no-password --username "$PG_ADMIN" --dbname "$PG_DATABASE" --set ON_ERROR_STOP=1 -Atc 'SELECT 1' > /dev/null 2>&1 || continue
      else
        timeout 3 sqlite3 "$DB" 'SELECT 1;' > /dev/null 2>&1 || continue
      fi
      if docker exec new-api wget -q -T 3 -O - http://127.0.0.1:3000/api/status 2>/dev/null | grep -Eq '"success"[[:space:]]*:[[:space:]]*true'; then return 0; fi
    fi
    sleep "${MAPLEAI_HEALTH_INTERVAL:-2}"
  done
  return 1
}

release_is_stopped() {
  local status present
  if status=$(docker inspect new-api --format '{{.State.Running}}' 2>/dev/null); then
    [[ $status == false ]]
  else
    present=$(docker ps -aq --filter 'name=^/new-api$') || return 1
    [[ -z $present ]]
  fi
}

release_restore() {
  local id=$1 record staging current
  [[ $id =~ ^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}$ ]] || { release_error 'Invalid rollback release identifier.'; return 1; }
  record="$STATE/$id"
  [[ -d "$record" && ! -L "$record" && -f "$record/ready" ]] || { release_error 'Rollback point is incomplete.'; return 1; }
  [[ -f "$STATE/current" && ! -L "$STATE/current" && $(cat "$STATE/current") == "$id" ]] || { release_error 'Rollback target is not the current release.'; return 1; }
  [[ $(cat "$record/app.path") == "$APP" && $(cat "$record/db.path") == "$DB" ]] || { release_error 'Rollback target does not match this deployment.'; return 1; }
  (cd "$record" && sha256sum --check --status checksums) || { release_error 'Rollback evidence failed integrity validation.'; return 1; }
  [[ $(cat "$record/previous.image") =~ ^sha256:[0-9a-f]{64}$ ]] || { release_error 'Invalid rollback image identity.'; return 1; }
  current=$(docker inspect new-api --format '{{.Image}}' 2>/dev/null) || { release_is_stopped || return 1; current=; }
  [[ -z $current || $current == "$(cat "$record/target.image")" || $current == "$(cat "$record/previous.image")" ]] || { release_error 'Running image does not match the rollback target.'; return 1; }
  [[ $(sqlite3 "$record/before.sqlite" 'PRAGMA quick_check;') == ok ]] || { release_error 'Rollback database integrity check failed.'; return 1; }
  [[ ! -L "$APP/.env" ]] || { release_error 'Deployment environment path changed.'; return 1; }
  staging="$APP/data/.restore-$id.sqlite"
  [[ ! -L "$staging" && ( ! -e "$staging" || -f "$staging" ) ]] || { release_error 'Database restoration path changed.'; return 1; }
  # .backup includes committed WAL content; never copy an active SQLite file.
  sqlite3 "$record/before.sqlite" ".backup '$staging'" || return 1
  chmod --reference="$DB" "$staging" || return 1
  chown --reference="$DB" "$staging" || return 1
  release_stop_app || return 1
  release_is_stopped || { release_error 'Application stop is unconfirmed; database was not replaced.'; return 1; }
  # Sidecars belong to the stopped newer database, never to the restored file.
  rm -f -- "$DB-wal" "$DB-shm" || return 1
  mv -f -- "$staging" "$DB" || return 1
  install -m 600 "$record/rollback.compose.json" "$APP/compose.yml" || return 1
  if [[ -f "$record/dotenv.present" ]]; then
    install -m 600 "$record/previous.dotenv" "$APP/.env" || return 1
  else
    rm -f -- "$APP/.env" || return 1
  fi
  release_compose up -d --no-deps --no-build --force-recreate new-api || return 1
  [[ $(docker inspect new-api --format '{{.Image}}') == "$(cat "$record/previous.image")" ]] || { release_error 'Rollback image activation is unconfirmed.'; return 1; }
  release_health true || { release_error 'Rollback started but its health check failed.'; return 1; }
  if [[ -s "$record/previous.current" ]]; then
    install -m 600 "$record/previous.current" "$STATE/current" || return 1
  else
    rm -f -- "$STATE/current" || return 1
  fi
  date -u +%FT%TZ > "$record/rolled-back"
  printf 'Rollback completed.\n'
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then
  if release_postgres_requested; then exec bash "$(dirname -- "${BASH_SOURCE[0]}")/mapleai-postgres-rollback.sh" "$@"; fi
  [[ $# == 1 ]] || { release_error 'Usage: mapleai-rollback.sh RELEASE_ID'; exit 1; }
  release_init
  trap release_unlock EXIT
  # Docker/SQLite output may contain configuration; keep it private.
  if ! release_restore "$1" > "$STATE/rollback.log" 2>&1; then
    release_error 'Rollback did not complete; inspect the private rollback log.'
    exit 1
  fi
  printf 'Rollback completed.\n'
fi
