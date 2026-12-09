#!/usr/bin/env bash
# Online complete PG dump plus an independent restore check, for scheduled use.
set +x
set -euo pipefail
umask 077
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
source "$SCRIPT_DIR/mapleai-postgres-common.sh"
[[ $# == 0 ]] || { release_error 'Usage: mapleai-postgres-backup.sh'; exit 1; }
release_pg_init
exec 3>&1
RECORD= PG_SHADOW=
release_pg_backup_finish() {
  local code=$?
  trap - EXIT
  if [[ -n $PG_SHADOW ]]; then release_pg_drop_clone >> "$RECORD/operations.log" 2>&1 || true; fi
  release_unlock
  if [[ $code != 0 ]]; then printf 'PostgreSQL backup validation failed; inspect private evidence.\n' >&3; fi
  exit "$code"
}
trap release_pg_backup_finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
ID="backup-$(date -u +%Y%m%dT%H%M%SZ)-$(python3 -c 'import secrets; print(secrets.token_hex(4))')"
RECORD="$STATE/$ID"
mkdir "$RECORD"
chmod 700 "$RECORD"
exec >> "$RECORD/operations.log" 2>&1
export PG_SHADOW="mapleai_${ID,,}"
PG_SHADOW=${PG_SHADOW//-/_}
release_pg_capture
release_pg_dump "$RECORD/backup.pgdump"
release_pg_clone "$RECORD/backup.pgdump"
release_pg_drop_clone
(cd "$RECORD" && sha256sum backup.pgdump app.path db.path previous.image previous.env rollback.compose.json original.compose postgres > checksums)
date -u +%FT%TZ > "$RECORD/verified"
printf 'PostgreSQL backup and restore validation completed. Backup identifier: %s\n' "$ID" >&3
