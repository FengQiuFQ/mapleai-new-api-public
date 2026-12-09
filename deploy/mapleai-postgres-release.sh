#!/usr/bin/env bash
set +x
set -euo pipefail
umask 077
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
source "$SCRIPT_DIR/mapleai-postgres-common.sh"
source "$SCRIPT_DIR/mapleai-release.sh"
[[ $# -ge 1 && $# -le 2 && $1 =~ ^[0-9a-f]{40}$ ]] || { release_error 'PostgreSQL release requires an exact full main commit SHA and optional private target compose.'; exit 1; }
REF=$1 TARGET_COMPOSE=${2:-}
release_pg_init
exec 3>&1
RECORD= SHADOW_NAME= PG_SHADOW= SHADOW_NETWORK= STOPPED=0 READY=0 FENCED=0
release_pg_finish() {
  local code=$?
  trap - EXIT
  if [[ -n $SHADOW_NAME ]]; then docker rm -f "$SHADOW_NAME" >> "$RECORD/operations.log" 2>&1 || true; fi
  if [[ -n $PG_SHADOW ]]; then release_pg_drop_clone >> "$RECORD/operations.log" 2>&1 || true; fi
  if [[ -n $SHADOW_NETWORK ]]; then
    docker network disconnect "$SHADOW_NETWORK" "$PG_CONTAINER" >> "$RECORD/operations.log" 2>&1 || true
    docker network rm "$SHADOW_NETWORK" >> "$RECORD/operations.log" 2>&1 || true
  fi
  if [[ $code != 0 && $STOPPED == 1 ]]; then
    if [[ $READY == 1 ]]; then
      if ! release_pg_restore "$ID" >> "$RECORD/operations.log" 2>&1; then printf 'Automatic rollback did not complete; inspect private release evidence.\n' >&3; fi
    else
      if [[ $FENCED == 1 ]]; then release_pg_unfence >> "$RECORD/operations.log" 2>&1 || true; fi
      if ! release_compose up -d --no-deps --no-build new-api >> "$RECORD/operations.log" 2>&1; then printf 'Original service restart is unconfirmed; inspect private release evidence.\n' >&3; fi
    fi
  fi
  release_unlock
  if [[ $code != 0 ]]; then printf 'Release failed; inspect private release evidence.\n' >&3; fi
  exit "$code"
}
trap release_pg_finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
SRC=$(realpath -e "${MAPLEAI_SRC:-/opt/new-api-deploy/src}" 2>/dev/null) || { release_error 'Source checkout is unavailable.'; exit 1; }
git -C "$SRC" fetch origin main --quiet > "$STATE/fetch.log" 2>&1
SHA=$(git -C "$SRC" rev-parse --verify "${REF}^{commit}")
release_check_source "$SRC" "$SHA" e3a55b400423273cdf6bdb596cf8ef7e8a4a5e3e
ID="$(date -u +%Y%m%dT%H%M%SZ)-${SHA:0:12}"
RECORD="$STATE/$ID"
mkdir "$RECORD"
chmod 700 "$RECORD"
exec >> "$RECORD/operations.log" 2>&1
printf '%s\n' "$SHA" > "$RECORD/target.sha"
export PG_SHADOW="mapleai_shadow_${ID,,}"
PG_SHADOW=${PG_SHADOW//-/_}
release_pg_capture "$TARGET_COMPOSE"
mkdir "$RECORD/source" "$RECORD/shadow" "$RECORD/shadow/logs"
git -C "$SRC" archive "$SHA" | tar -x -C "$RECORD/source"
if [[ ! -s "$RECORD/source/VERSION" ]]; then printf '%s\n' "${SHA:0:12}" > "$RECORD/source/VERSION"; fi
docker build --label "org.opencontainers.image.revision=$SHA" -q -t "new-api:${SHA:0:12}" "$RECORD/source" > "$RECORD/build.log" 2>&1
docker image inspect "new-api:${SHA:0:12}" --format '{{.Id}}' > "$RECORD/target.image"
[[ $(cat "$RECORD/target.image") =~ ^sha256:[0-9a-f]{64}$ ]]
release_pg_dump "$RECORD/shadow.pgdump"
release_pg_clone "$RECORD/shadow.pgdump"
SHADOW_NETWORK="mapleai-shadow-$ID"
docker network create --internal "$SHADOW_NETWORK"
docker network connect --alias "$PG_HOST" "$SHADOW_NETWORK" "$PG_CONTAINER"
SHADOW_NAME="mapleai-shadow-$ID"
mapfile -d '' -t SHADOW_RUNTIME < "$RECORD/shadow.runtime.args"
docker run -d --name "$SHADOW_NAME" --network "$SHADOW_NETWORK" --env-file "$RECORD/shadow.env" \
  "${SHADOW_RUNTIME[@]}" \
  --mount "type=bind,src=$RECORD/shadow,dst=/data" --mount "type=bind,src=$RECORD/shadow/logs,dst=/app/logs" \
  "$(cat "$RECORD/target.image")" --log-dir /app/logs
SHADOW_OK=0
for ((i=0; i<${MAPLEAI_HEALTH_ATTEMPTS:-40}; i++)); do
  if docker exec "$SHADOW_NAME" wget -q -T 5 -O - http://127.0.0.1:3000/api/status | grep -Eq '"success"[[:space:]]*:[[:space:]]*true'; then SHADOW_OK=1; break; fi
  sleep "${MAPLEAI_HEALTH_INTERVAL:-2}"
done
[[ $SHADOW_OK == 1 ]] || { release_error 'Isolated PostgreSQL migration/startup check failed.'; exit 1; }
docker rm -f "$SHADOW_NAME"
SHADOW_NAME=
release_pg_drop_clone

STOPPED=1
release_compose stop --timeout 30 new-api
release_is_stopped
FENCED=1
release_pg_fence
release_pg_dump "$RECORD/before.pgdump"
# Prove the actual final restore point is readable/restorable before activation.
release_pg_clone "$RECORD/before.pgdump"
release_pg_drop_clone
(cd "$RECORD" && sha256sum before.pgdump rollback.compose.json previous.image target.image target.sha app.path db.path previous.current original.compose previous.env postgres > checksums)
if [[ -f "$RECORD/dotenv.present" ]]; then (cd "$RECORD" && sha256sum dotenv.present previous.dotenv >> checksums); fi
touch "$RECORD/ready"
printf '%s\n' "$ID" > "$STATE/current"
READY=1
python3 - "$RECORD" <<'PY'
import json, pathlib, sys
record = pathlib.Path(sys.argv[1])
config = json.loads((record / 'target.compose.json').read_text())
config['services']['new-api']['image'] = (record / 'target.image').read_text().strip()
(record / 'target.compose.json').write_text(json.dumps(config))
PY
install -m 600 "$RECORD/target.compose.json" "$APP/compose.yml"
release_pg_unfence
FENCED=0
release_compose up -d --no-deps --no-build --force-recreate new-api
[[ $(docker inspect new-api --format '{{.Image}}') == "$(cat "$RECORD/target.image")" ]]
release_health || { release_error 'Production health check failed.'; exit 1; }
date -u +%FT%TZ > "$RECORD/committed"
printf 'Release completed. Rollback identifier: %s\n' "$ID" >&3
