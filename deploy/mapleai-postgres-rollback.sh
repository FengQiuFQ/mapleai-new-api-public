#!/usr/bin/env bash
set +x
set -euo pipefail
umask 077
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
source "$SCRIPT_DIR/mapleai-postgres-common.sh"
[[ $# == 1 ]] || { release_error 'Usage: mapleai-rollback.sh RELEASE_ID'; exit 1; }
release_pg_init
trap release_unlock EXIT
if ! release_pg_restore "$1" > "$STATE/rollback.log" 2>&1; then
  release_error 'Rollback did not complete; inspect the private rollback log.'
  exit 1
fi
printf 'Rollback completed.\n'
