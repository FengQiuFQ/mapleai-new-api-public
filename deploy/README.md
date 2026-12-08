# SQLite release and rollback

`mapleai-release.sh` is the deployment gate for the existing `new-api` compose service. Install it and `mapleai-rollback.sh` together. Dependencies: Bash, Git, Docker Compose v2 with JSON config output, Python 3, SQLite CLI, GNU coreutils and tar. This entrypoint deliberately covers the current single SQLite database only.

The default application, source and private release-state directories match the existing server layout. Set `MAPLEAI_APP`, `MAPLEAI_SRC` and `MAPLEAI_STATE` only when installing into another known layout. The existing data bind mount must map the application data directory to `/data`, with `one-api.db` as the SQLite database. Existing production must already be running; this script does not initialize or replace a missing production database.

Before the first at-rest rollout, put the stable 32-byte hexadecimal `TOTP_ENCRYPTION_KEY` into the intended production compose environment. The script never generates or changes a key. If an `auth_data_secrets` fallback key exists, configure that same value. An existing sealed-key check is subsequently verified by the actual isolated application startup. Preserve the existing session and other key environment; the old effective environment is recorded privately for rollback.

```bash
bash deploy/mapleai-release.sh main TARGET_COMPOSE_JSON
# An exact full SHA already reachable from origin/main is also accepted.
bash deploy/mapleai-rollback.sh RELEASE_ID
```

`TARGET_COMPOSE_JSON` is a private mode-600 result of `docker compose config --format json` containing the intended environment. All services, networks and application settings outside image/environment must match current production. Production compose is left untouched until shadow validation and the stopped-service backup finish. Omit this argument only if the intended settings are already in the current compose. The release prints a non-secret release identifier. Rollback requires that exact identifier and checks the current-release pointer, application/database identity, immutable image IDs, backup integrity and saved-file hashes before changing production. A stale release point or modified backup is rejected. Private restore material and logs use mode 600 under a mode-700 state directory. Do not copy or publish those files: resolved compose and container inspection contain usable secrets.

Release order:

1. Fetch main, require the actual deployed minimum-source baseline `e3a55b400423273cdf6bdb596cf8ef7e8a4a5e3e`, resolve the full commit, archive that exact source, build and record its immutable image ID and revision label. The source checkout is not reset or cleaned.
2. Record the previous immutable image, actual container environment, original compose, resolved compose and optional `.env`. The rollback compose freezes the previous environment and image, including keys that differ from the upcoming configuration. Dollar signs remain literal when compose reloads these files. A prior image without a revision label is recorded as `unknown`, never assigned an invented SHA.
3. Make an online SQLite `.backup` into an independent shadow directory. Run the new image with `--network none`, only the copy and its separate logs mounted, and the necessary production environment. Use `NODE_TYPE=master` so the actual migration path executes; disable Redis, external log routing, backup and batch aggregation. Master startup jobs can affect only this copy/ephemeral container, and the disconnected network blocks real email and upstream traffic. This validates migration/startup, not public routing, authorization or production request behavior.
4. Stop only `new-api`, confirm it stopped, and make the final SQLite `.backup` with committed WAL content. Record the complete rollback point before switching compose to the new immutable image. Start only `new-api` with `--no-deps --no-build` and check the actual image and local API health.
5. On a cutover failure or explicit manual rollback, validate the selected point, prepare a consistent restore file through SQLite `.backup`, stop only `new-api`, confirm the stop, discard the stopped newer database's WAL/SHM sidecars and atomically replace the main file. Restore the corresponding frozen compose/key environment and optional `.env`, then start and verify the previous image. The Tunnel service is never stopped and `compose down` is never used.

A rollback restores the pre-cutover database, so writes accepted by the new release after that snapshot are not retained. Keep the private evidence until release acceptance. If stop, restoration or old-image health is unconfirmed, the command reports failure and retains the evidence/current identifier for a deliberate retry; it does not claim rollback succeeded. A process killed with SIGKILL can leave the atomic lock directory behind; inspect the process and private state before removing a stale lock. Do not delete the SQLite files or rerun the release to resolve that condition.

Run the focused local tests without Docker or production access:

```bash
bash deploy/tests/release-test.sh
```

The source guard test uses real local Git commits and reachable refs to check the actual guard function, substituting its fixture minimum without changing the production baseline. The deployment fixture invokes the real shell entrypoints with fake Docker/Git operations and real SQLite backup API behavior. It covers a committed WAL, first shadow failure with production unchanged, post-migration health failure with database/image/environment restoration, explicit manual rollback, wrong-target/tampered-backup/symlink rejection, installation-key mismatch and an unconfirmed stop. It does not certify a production deployment or a real application migration.
