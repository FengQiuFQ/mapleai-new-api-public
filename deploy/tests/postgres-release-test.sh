#!/usr/bin/env bash
set -euo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
bash -n "$HERE/../mapleai-postgres-common.sh" "$HERE/../mapleai-postgres-release.sh" "$HERE/../mapleai-postgres-rollback.sh" "$HERE/../mapleai-postgres-backup.sh"
exec "${MAPLEAI_TEST_PYTHON:-python3}" "$HERE/postgres_release_fixture.py"
