#!/usr/bin/env bash
set -euo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
bash -n "$HERE/../mapleai-release.sh" "$HERE/../mapleai-rollback.sh"
bash "$HERE/source-guard-test.sh"
exec "${MAPLEAI_TEST_PYTHON:-python3}" "$HERE/release_fixture.py"
