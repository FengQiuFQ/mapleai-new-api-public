#!/usr/bin/env bash
set -euo pipefail
HERE=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
source "$HERE/../mapleai-release.sh"
FIXTURE=$(mktemp -d "${TMPDIR:-/tmp}/mapleai-source.XXXXXX")
[[ $(basename "$FIXTURE") == mapleai-source.* && $(realpath -e "$(dirname "$FIXTURE")") == "$(realpath -e "${TMPDIR:-/tmp}")" ]]
trap 'rm -rf -- "$FIXTURE"' EXIT
git init -q -b main "$FIXTURE/repo"
printf 'base\n' > "$FIXTURE/repo/source"
git -C "$FIXTURE/repo" add source
git -C "$FIXTURE/repo" -c user.name=fixture -c user.email=fixture@example.invalid commit -qm base
BASE=$(git -C "$FIXTURE/repo" rev-parse HEAD)
printf 'next\n' > "$FIXTURE/repo/source"
git -C "$FIXTURE/repo" add source
git -C "$FIXTURE/repo" -c user.name=fixture -c user.email=fixture@example.invalid commit -qm next
HEAD=$(git -C "$FIXTURE/repo" rev-parse HEAD)
git -C "$FIXTURE/repo" update-ref refs/remotes/origin/main "$HEAD"
release_check_source "$FIXTURE/repo" "$HEAD" "$BASE"
if release_check_source "$FIXTURE/repo" "$BASE" "$HEAD" 2>/dev/null; then exit 1; fi
git -C "$FIXTURE/repo" checkout -q --orphan isolated
git -C "$FIXTURE/repo" -c user.name=fixture -c user.email=fixture@example.invalid commit -qm isolated
ISOLATED=$(git -C "$FIXTURE/repo" rev-parse HEAD)
if release_check_source "$FIXTURE/repo" "$ISOLATED" "$BASE" 2>/dev/null; then exit 1; fi
printf 'Source guard: reachable target accepted; old and unrelated targets rejected.\n'
