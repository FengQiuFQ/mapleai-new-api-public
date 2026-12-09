#!/usr/bin/env bash
# PostgreSQL lifecycle helpers; credentials remain in private app env files.
set +x
set -euo pipefail
umask 077
PG_SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
source "$PG_SCRIPT_DIR/mapleai-rollback.sh"

release_pg_init() {
  local config=${MAPLEAI_POSTGRES_CONFIG:-/opt/new-api-postgres/deploy.env} key value
  if [[ -e $config || -L $config ]]; then
    [[ -f $config && ! -L $config && $(stat -c %a "$config") == 600 && $(stat -c %u "$config") == "$(id -u)" ]] || { release_error 'PostgreSQL metadata must be a private owned regular file.'; return 1; }
    while IFS='=' read -r key value || [[ -n $key ]]; do
      [[ -n $key && $key != \#* ]] || continue
      case "$key" in
        MAPLEAI_POSTGRES_CONTAINER|MAPLEAI_POSTGRES_DATABASE|MAPLEAI_POSTGRES_ADMIN_USER|MAPLEAI_POSTGRES_APP_USER|MAPLEAI_POSTGRES_HOST|MAPLEAI_POSTGRES_NETWORK)
          [[ $value =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,62}$ ]] || { release_error 'Invalid PostgreSQL deployment metadata.'; return 1; }
          export "$key=$value" ;;
        *) release_error 'Unexpected PostgreSQL metadata field.'; return 1 ;;
      esac
    done < "$config"
  fi
  PG_CONTAINER=${MAPLEAI_POSTGRES_CONTAINER:-}
  PG_DATABASE=${MAPLEAI_POSTGRES_DATABASE:-}
  PG_ADMIN=${MAPLEAI_POSTGRES_ADMIN_USER:-}
  PG_USER=${MAPLEAI_POSTGRES_APP_USER:-}
  PG_HOST=${MAPLEAI_POSTGRES_HOST:-}
  PG_NETWORK=${MAPLEAI_POSTGRES_NETWORK:-}
  for value in "$PG_CONTAINER" "$PG_DATABASE" "$PG_ADMIN" "$PG_USER" "$PG_HOST" "$PG_NETWORK"; do
    [[ $value =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,62}$ ]] || { release_error 'PostgreSQL metadata is missing or invalid.'; return 1; }
  done
  [[ $PG_DATABASE != postgres && $PG_DATABASE != template* && $PG_USER != "$PG_ADMIN" ]] || { release_error 'A dedicated production database and application role are required.'; return 1; }
  APP=$(realpath -e "${MAPLEAI_APP:-/opt/new-api}" 2>/dev/null) || { release_error 'Deployment directory is unavailable.'; return 1; }
  STATE=${MAPLEAI_STATE:-/opt/new-api-deploy/releases}
  [[ ! -L $STATE ]] || { release_error 'Release state must be a real directory.'; return 1; }
  mkdir -p "$STATE"
  STATE=$(realpath -e "$STATE")
  chmod 700 "$STATE"
  [[ -f "$APP/compose.yml" && ! -L "$APP/compose.yml" ]] || { release_error 'Existing deployment compose is required.'; return 1; }
  DB="postgres:$PG_CONTAINER/$PG_DATABASE/$PG_USER/$PG_ADMIN/$PG_HOST/$PG_NETWORK"
  mkdir "$STATE/.lock" 2>/dev/null || { release_error 'Another release or rollback holds the lock.'; return 1; }
  LOCKED=1
}

release_pg_sql() {
  docker exec -i --user postgres "$PG_CONTAINER" psql -X --no-password --username "$PG_ADMIN" --dbname postgres --set ON_ERROR_STOP=1 --set "app_user=$PG_USER" --set "database=$PG_DATABASE" --set "shadow=${PG_SHADOW:-unused}" "$@"
}

release_pg_capture() {
  local target_compose=${1:-}
  printf '%s\n' "$APP" > "$RECORD/app.path"
  printf '%s\n' "$DB" > "$RECORD/db.path"
  touch "$RECORD/postgres"
  install -m 600 "$APP/compose.yml" "$RECORD/original.compose"
  [[ ! -L "$APP/.env" ]] || { release_error 'Deployment environment must be a regular file.'; return 1; }
  if [[ -f "$APP/.env" ]]; then install -m 600 "$APP/.env" "$RECORD/previous.dotenv"; touch "$RECORD/dotenv.present"; fi
  if [[ -f "$STATE/current" ]]; then install -m 600 "$STATE/current" "$RECORD/previous.current"; else : > "$RECORD/previous.current"; fi
  docker inspect new-api > "$RECORD/previous.inspect.json"
  docker inspect "$PG_CONTAINER" > "$RECORD/postgres.inspect.json"
  release_compose config --format json > "$RECORD/compose.json"
  if [[ -n $target_compose ]]; then
    [[ -f $target_compose && ! -L $target_compose && $(stat -c %a "$target_compose") == 600 ]] || { release_error 'Target compose must be a private regular JSON file.'; return 1; }
    install -m 600 "$target_compose" "$RECORD/target.input.json"
  else install -m 600 "$RECORD/compose.json" "$RECORD/target.input.json"; fi
  python3 "$PG_SCRIPT_DIR/mapleai-postgres-config.py" prepare "$RECORD"
  release_pg_check
}

release_pg_check() {
  local result allow_fenced=${1:-false}
  result=$(release_pg_sql -At --set "allow_fenced=$allow_fenced" <<'SQL'
SELECT current_setting('server_version_num')::integer BETWEEN 160000 AND 169999
 AND (SELECT (rolcanlogin OR :'allow_fenced'::boolean) AND NOT rolsuper AND NOT rolcreatedb AND NOT rolcreaterole AND NOT rolreplication FROM pg_roles WHERE rolname=:'app_user')
 AND (SELECT pg_get_userbyid(datdba)=:'app_user' FROM pg_database WHERE datname=:'database')
 AND NOT EXISTS (SELECT 1 FROM pg_auth_members m JOIN pg_roles r ON r.oid=m.roleid OR r.oid=m.member WHERE r.rolname=:'app_user')
 AND NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolcanlogin AND rolname NOT IN (:'app_user', current_user) AND has_database_privilege(oid, :'database', 'CONNECT'));
SQL
  ) || return 1
  [[ $result == t ]] || { release_error 'PostgreSQL ownership, role isolation or server version check failed.'; return 1; }
}

release_pg_fence() {
  release_pg_sql > /dev/null <<'SQL'
ALTER ROLE :"app_user" NOLOGIN;
SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname=:'database' AND pid<>pg_backend_pid();
SQL
}

release_pg_unfence() { printf 'ALTER ROLE :"app_user" LOGIN;\n' | release_pg_sql > /dev/null; }

release_pg_dump() {
  docker exec --user postgres "$PG_CONTAINER" pg_dump --no-password --username "$PG_ADMIN" --format custom --create --dbname "$PG_DATABASE" > "$1"
  [[ -s $1 ]]
  docker exec -i --user postgres "$PG_CONTAINER" pg_restore --list < "$1" > /dev/null
}

release_pg_clone() {
  # Never print SQL errors here: the CREATE ROLE input contains its password.
  python3 "$PG_SCRIPT_DIR/mapleai-postgres-config.py" create-shadow "$RECORD" | release_pg_sql > /dev/null 2>&1 || { release_error 'Isolated PostgreSQL database creation failed.'; return 1; }
  docker exec -i --user postgres "$PG_CONTAINER" pg_restore --no-password --username "$PG_ADMIN" --exit-on-error --no-owner --no-privileges --role "$PG_SHADOW" --dbname "$PG_SHADOW" < "$1"
}

release_pg_drop_clone() {
  release_pg_sql > /dev/null <<'SQL'
DROP DATABASE IF EXISTS :"shadow" WITH (FORCE);
DROP ROLE IF EXISTS :"shadow";
SQL
}

release_pg_restore() {
  local id=$1 current
  [[ $id =~ ^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{12}$ ]] || { release_error 'Invalid rollback release identifier.'; return 1; }
  RECORD="$STATE/$id"
  [[ -d $RECORD && ! -L $RECORD && -f "$RECORD/ready" && -f "$RECORD/postgres" ]] || { release_error 'PostgreSQL rollback point is incomplete.'; return 1; }
  [[ -f "$STATE/current" && ! -L "$STATE/current" && $(cat "$STATE/current") == "$id" ]] || { release_error 'Rollback target is not the current release.'; return 1; }
  [[ $(cat "$RECORD/app.path") == "$APP" && $(cat "$RECORD/db.path") == "$DB" ]] || { release_error 'Rollback target does not match this deployment.'; return 1; }
  (cd "$RECORD" && sha256sum --check --status checksums) || { release_error 'Rollback evidence failed integrity validation.'; return 1; }
  [[ $(cat "$RECORD/previous.image") =~ ^sha256:[0-9a-f]{64}$ ]] || { release_error 'Invalid rollback image identity.'; return 1; }
  current=$(docker inspect new-api --format '{{.Image}}' 2>/dev/null) || { release_is_stopped || return 1; current=; }
  [[ -z $current || $current == "$(cat "$RECORD/target.image")" || $current == "$(cat "$RECORD/previous.image")" ]] || { release_error 'Running image does not match the rollback target.'; return 1; }
  [[ ! -L "$APP/.env" ]] || { release_error 'Deployment environment path changed.'; return 1; }
  release_pg_check true || return 1
  docker exec -i --user postgres "$PG_CONTAINER" pg_restore --list < "$RECORD/before.pgdump" > /dev/null || return 1
  release_compose stop --timeout 30 new-api || return 1
  release_is_stopped || { release_error 'Application stop is unconfirmed; PostgreSQL was not restored.'; return 1; }
  release_pg_fence || return 1
  # Restore the exact stopped-writer dump, including ownership/ACL/database
  # metadata. NOLOGIN is cluster state and survives DROP/CREATE DATABASE.
  docker exec -i --user postgres "$PG_CONTAINER" pg_restore --no-password --username "$PG_ADMIN" --exit-on-error --clean --if-exists --create --dbname postgres < "$RECORD/before.pgdump" || return 1
  install -m 600 "$RECORD/rollback.compose.json" "$APP/compose.yml" || return 1
  if [[ -f "$RECORD/dotenv.present" ]]; then install -m 600 "$RECORD/previous.dotenv" "$APP/.env" || return 1; else rm -f -- "$APP/.env" || return 1; fi
  release_pg_unfence || return 1
  release_compose up -d --no-deps --no-build --force-recreate new-api || return 1
  [[ $(docker inspect new-api --format '{{.Image}}') == "$(cat "$RECORD/previous.image")" ]] || { release_error 'Rollback image activation is unconfirmed.'; return 1; }
  release_health || { release_error 'Rollback started but its health check failed.'; return 1; }
  if [[ -s "$RECORD/previous.current" ]]; then install -m 600 "$RECORD/previous.current" "$STATE/current" || return 1; else rm -f -- "$STATE/current" || return 1; fi
  date -u +%FT%TZ > "$RECORD/rolled-back"
}
