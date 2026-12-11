#!/usr/bin/env bash
set +x
set -euo pipefail
umask 077
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
source "$SCRIPT_DIR/mapleai-rollback.sh"

release_check_source() {
  local checkout=$1 commit=$2 minimum=$3
  git -C "$checkout" merge-base --is-ancestor "$commit" origin/main || { release_error 'Selected source is outside production main.'; return 1; }
  git -C "$checkout" merge-base --is-ancestor "$minimum" "$commit" || { release_error 'Selected source predates the production release baseline.'; return 1; }
}

if [[ ${BASH_SOURCE[0]} != "$0" ]]; then return 0; fi
if release_postgres_requested; then exec bash "$SCRIPT_DIR/mapleai-postgres-release.sh" "$@"; fi

[[ $# -le 2 ]] || { release_error 'Usage: mapleai-release.sh [main|FULL_COMMIT_SHA] [TARGET_COMPOSE_JSON]'; exit 1; }
REF=${1:-main}
TARGET_COMPOSE=${2:-}
[[ $REF == main || $REF =~ ^[0-9a-f]{40}$ ]] || { release_error 'Select main or an exact full commit SHA.'; exit 1; }
release_init
exec 3>&1
RECORD= SHADOW_NAME= STOPPED=0 READY=0
release_finish() {
  local code=$?
  trap - EXIT
  if [[ -n $SHADOW_NAME ]]; then docker rm -f "$SHADOW_NAME" >> "$RECORD/operations.log" 2>&1 || true; fi
  if [[ $code != 0 && $STOPPED == 1 ]]; then
    if [[ $READY == 1 ]]; then
      if ! release_restore "$ID" >> "$RECORD/operations.log" 2>&1; then
        printf 'Automatic rollback did not complete; inspect private release evidence.\n' >&2
      fi
    else
      # No new image or schema was started; only restart the original service.
      if ! release_compose up -d --no-deps --no-build new-api >> "$RECORD/operations.log" 2>&1; then
        printf 'Original service restart is unconfirmed; inspect private release evidence.\n' >&2
      fi
    fi
  fi
  release_unlock
  if [[ $code != 0 ]]; then printf 'Release failed; inspect private release evidence.\n' >&3; fi
  exit "$code"
}
trap release_finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

SRC=$(realpath -e "${MAPLEAI_SRC:-/opt/new-api-deploy/src}" 2>/dev/null) || { release_error 'Source checkout is unavailable.'; exit 1; }
git -C "$SRC" fetch origin main --quiet > "$STATE/fetch.log" 2>&1
if [[ $REF == main ]]; then REF=origin/main; fi
SHA=$(git -C "$SRC" rev-parse --verify "${REF}^{commit}")
release_check_source "$SRC" "$SHA" e3a55b400423273cdf6bdb596cf8ef7e8a4a5e3e
ID="$(date -u +%Y%m%dT%H%M%SZ)-${SHA:0:12}"
RECORD="$STATE/$ID"
mkdir "$RECORD"
chmod 700 "$RECORD"
# Never emit raw Docker logs, resolved environment, or filesystem paths.
exec >> "$RECORD/operations.log" 2>&1
printf '%s\n' "$SHA" > "$RECORD/target.sha"
printf '%s\n' "$APP" > "$RECORD/app.path"
printf '%s\n' "$DB" > "$RECORD/db.path"
install -m 600 "$APP/compose.yml" "$RECORD/original.compose"
[[ ! -L "$APP/.env" ]] || { release_error 'Deployment environment must be a regular file.'; exit 1; }
if [[ -f "$APP/.env" ]]; then
  install -m 600 "$APP/.env" "$RECORD/previous.dotenv"
  touch "$RECORD/dotenv.present"
fi
if [[ -f "$STATE/current" ]]; then install -m 600 "$STATE/current" "$RECORD/previous.current"; else : > "$RECORD/previous.current"; fi
docker inspect new-api > "$RECORD/previous.inspect.json"
release_compose config --format json > "$RECORD/compose.json"
if [[ -n $TARGET_COMPOSE ]]; then
  [[ -f $TARGET_COMPOSE && ! -L $TARGET_COMPOSE && $(stat -c %a "$TARGET_COMPOSE") == 600 ]] || { release_error 'Target compose must be a private regular JSON file.'; exit 1; }
  install -m 600 "$TARGET_COMPOSE" "$RECORD/target.input.json"
else
  install -m 600 "$RECORD/compose.json" "$RECORD/target.input.json"
fi

# Render both configurations before stopping production. Preserve the old
# effective key environment even when the upcoming compose adds an at-rest key.
python3 - "$RECORD" "$DB" <<'PY'
import json, pathlib, re, sqlite3, sys
record, db_path = pathlib.Path(sys.argv[1]), sys.argv[2]
old = json.loads((record / 'previous.inspect.json').read_text())[0]
# Compose's resolved JSON escapes literal dollars for a future compose parse.
# Work with effective strings here, then escape exactly once when publishing.
config = json.loads((record / 'compose.json').read_text().replace('$$', '$'))
target_config = json.loads((record / 'target.input.json').read_text().replace('$$', '$'))
def unchanged(compose):
    result = json.loads(json.dumps(compose))
    result['services']['new-api'].pop('environment', None)
    result['services']['new-api'].pop('image', None)
    result['services']['new-api'].pop('env_file', None)
    return result
assert unchanged(config) == unchanged(target_config), 'Only the application image/environment may change.'
service = target_config['services']['new-api']
previous = dict(item.split('=', 1) for item in old['Config']['Env'])
target = previous | {key: str(value) for key, value in service.get('environment', {}).items() if value is not None}
for env in (previous, target):
    assert not env.get('SQL_DSN') or env['SQL_DSN'].startswith('local'), 'Only SQLite is supported.'
    assert not env.get('LOG_SQL_DSN') or env['LOG_SQL_DSN'].startswith('local'), 'Separate external log database is outside this release.'
    assert env.get('SQLITE_PATH', 'one-api.db') in ('one-api.db', '/data/one-api.db'), 'Unexpected database location.'
assert old['Config']['Labels']['com.docker.compose.service'] == 'new-api', 'Unexpected service identity.'
assert old['Config']['Labels']['com.docker.compose.project'] == config['name'], 'Unexpected compose project.'
assert old['State']['Running'], 'Production service must be running before release.'
assert any(m['Type'] == 'bind' and m['Destination'] == '/data' and pathlib.Path(m['Source']).resolve() == pathlib.Path(db_path).parent.resolve() for m in old['Mounts']), 'Unexpected data mount.'
key = target.get('TOTP_ENCRYPTION_KEY', '').strip()
assert re.fullmatch('[0-9a-fA-F]{64}', key), 'Configure the stable TOTP_ENCRYPTION_KEY before release.'
with sqlite3.connect('file:' + db_path + '?mode=ro', uri=True) as db:
    if db.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name='auth_data_secrets'").fetchone():
        fallback = db.execute("SELECT value FROM auth_data_secrets WHERE key='totp_encryption_key'").fetchone()
        assert not fallback or fallback[0].strip().lower() == key.lower(), 'Existing fallback requires its original installation key.'
assert re.fullmatch('sha256:[0-9a-f]{64}', old['Image']), 'Missing previous immutable image.'
(record / 'previous.image').write_text(old['Image'] + '\n')
revision = old['Config'].get('Labels', {}).get('org.opencontainers.image.revision', '')
(record / 'previous.sha').write_text(revision if re.fullmatch('[0-9a-f]{40}', revision) else 'unknown')
(record / 'previous.env').write_text(''.join(key + '=' + value + '\n' for key, value in previous.items()))
rollback = json.loads(json.dumps(config))
rollback['services']['new-api']['image'] = old['Image']
rollback['services']['new-api']['environment'] = previous
rollback['services']['new-api'].pop('env_file', None)
(record / 'rollback.compose.json').write_text(json.dumps(rollback).replace('$', '$$'))
target_config['services']['new-api']['environment'] = target
target_config['services']['new-api'].pop('env_file', None)
target_config['services']['new-api']['healthcheck'] = {'test': ['CMD-SHELL', 'wget -q -T 3 -O - http://127.0.0.1:3000/api/readyz | grep -Eq \'"success"[[:space:]]*:[[:space:]]*true\''], 'interval': '30s', 'timeout': '5s', 'retries': 3}
target_config['services']['new-api']['stop_grace_period'] = str(2 * max(0, int(target.get('SHUTDOWN_TIMEOUT_SECONDS') or '120')) + 15) + 's'
(record / 'target.compose.json').write_text(json.dumps(target_config).replace('$', '$$'))
shadow = target | {'NODE_TYPE': 'master', 'SQL_DSN': 'local', 'LOG_SQL_DSN': '', 'SQLITE_PATH': '/data/one-api.db', 'REDIS_CONN_STRING': '', 'BACKUP_ENABLED': 'false', 'BATCH_UPDATE_ENABLED': 'false', 'ENABLE_PPROF': 'false'}
assert all('\n' not in value and '\r' not in value for value in shadow.values()), 'Multiline environment requires explicit review.'
(record / 'shadow.env').write_text(''.join(key + '=' + value + '\n' for key, value in shadow.items()))
PY

mkdir "$RECORD/source" "$RECORD/shadow" "$RECORD/shadow/logs"
git -C "$SRC" archive "$SHA" | tar -x -C "$RECORD/source"
if [[ ! -s "$RECORD/source/VERSION" ]]; then printf '%s\n' "${SHA:0:12}" > "$RECORD/source/VERSION"; fi
docker build --label "org.opencontainers.image.revision=$SHA" -q -t "new-api:${SHA:0:12}" "$RECORD/source" > "$RECORD/build.log" 2>&1
docker image inspect "new-api:${SHA:0:12}" --format '{{.Id}}' > "$RECORD/target.image"
[[ $(cat "$RECORD/target.image") =~ ^sha256:[0-9a-f]{64}$ ]]
sqlite3 "$DB" ".backup '$RECORD/shadow/one-api.db'"
SHADOW_NAME="mapleai-shadow-$ID"
docker run -d --name "$SHADOW_NAME" --network none --env-file "$RECORD/shadow.env" \
  --mount "type=bind,src=$RECORD/shadow,dst=/data" --mount "type=bind,src=$RECORD/shadow/logs,dst=/app/logs" \
  "$(cat "$RECORD/target.image")" --log-dir /app/logs
SHADOW_OK=0
for ((i=0; i<${MAPLEAI_HEALTH_ATTEMPTS:-40}; i++)); do
  if docker exec "$SHADOW_NAME" wget -q -T 3 -O - http://127.0.0.1:3000/api/readyz | grep -Eq '"success"[[:space:]]*:[[:space:]]*true'; then SHADOW_OK=1; break; fi
  sleep "${MAPLEAI_HEALTH_INTERVAL:-2}"
done
docker logs "$SHADOW_NAME" > "$RECORD/shadow.log" 2>&1 || true
[[ $SHADOW_OK == 1 ]] || { release_error 'Isolated migration/startup check failed.'; exit 1; }
docker rm -f "$SHADOW_NAME"
SHADOW_NAME=
[[ $(sqlite3 "$RECORD/shadow/one-api.db" 'PRAGMA quick_check;') == ok ]]

# The final restore point is made after writers stop, not before the shadow run.
STOPPED=1
release_stop_app
release_is_stopped
sqlite3 "$DB" ".backup '$RECORD/before.sqlite'"
[[ $(sqlite3 "$RECORD/before.sqlite" 'PRAGMA quick_check;') == ok ]]
(cd "$RECORD" && sha256sum before.sqlite rollback.compose.json previous.image target.image target.sha app.path db.path previous.current original.compose previous.env > checksums)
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
release_compose up -d --no-deps --no-build --force-recreate new-api
[[ $(docker inspect new-api --format '{{.Image}}') == "$(cat "$RECORD/target.image")" ]]
release_health || { release_error 'Production health check failed.'; exit 1; }
date -u +%FT%TZ > "$RECORD/committed"
printf 'Release completed. Rollback identifier: %s\n' "$ID" >&3
