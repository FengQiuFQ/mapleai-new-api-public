# Release and rollback

## Active service monitoring

The existing channel-health settings control `monitor_setting.active_monitor_enabled` and
`monitor_setting.intelligence_enabled`. Active monitoring dispatches availability checks every
60 seconds and local numeric fingerprint identification of GPT models every two hours on the hour
(00:00, 02:00, … UTC+8), using the normal adapter/model mapping. Availability uses the channel's
test model; identification rotates through the channel's declared GPT text models, fixing the same
requested model throughout each check and its rechecks. Other public provider categories and model
families do not receive identification requests. Manually disabled channels are skipped; automatically disabled channels
remain eligible for recovery. Set the existing test concurrency to cover the channel inventory
within a minute (maximum 32). Each request has a 45-second deadline; an identification cycle
has a four-minute budget per channel. The scheduled legacy test is
suppressed while active monitoring is on; manual tests remain available.

Public cards show availability and first-token latency, a refresh countdown, history columns and
the latest 30 identification results, tested and candidate model names, confidence and sample counts.
Each check stops at its first valid sample and adopts confidence strictly above 60%. A zero-sample
check retries at most three times (four total requests). A mismatch triggers at most two rechecks;
any matching result above 60% wins and stops the cycle. Empty or low-confidence rechecks never clear
a confirmed mismatch. A complete cycle has at most twelve requests within the four-minute budget.
Sample/request counts include the actual work; confidence belongs to the selected check. Unlisted
requested model names are compared directly with the candidate rather than blocked by an absent
baseline entry. No additional behavioral probes follow a usable numeric sample. Incomplete attempts
stay in administrator diagnostics, outside the public completed-result history. The default 90-minute
live view has 90 one-minute columns; longer history ranges retain aggregated columns.
The sampler does not send credentials to an external audit service.
Probe storage contains metadata, never prompts, answers, URLs or
credentials; public results contain no channel IDs or provider configuration. Missing, unsupported
or incomplete evidence is not a confirmed outage or model substitution. Active samples feed the
existing continuous 10-minute-hide / 2-minute-recovery discovery rule for cards, APIs and model
listing. Cache statistics remain internal and do not color the availability columns.

The new probe tables migrate through the normal release shadow. Verify the first availability
cycle and first identification cycle after enabling both options; retain the pre-release PostgreSQL
restore point. Turning monitoring off restores the existing observed-request status path.

Administrators use Channels → Edit channel → Routing → Channel monitoring to opt each channel
into availability probing and GPT-only two-hour identification independently. Both flags live in the
existing channel settings JSON; missing flags inherit enabled behavior. The identification switch
is shown only when a GPT text model and a GPT/unclassified public group are configured; the server
enforces the same category restriction, including mixed-model Claude channels.
The existing Group display → Visible switch controls service status, API discovery and model
listing independently; manual hiding is never undone by an automatic recovery. Turning off all
availability probes in a group clears its automatic-hide decision and keeps observed traffic
statistics available.

Channel internal names identify private routes for administrators. API keys, service status and
the model catalog use the public group name and description instead. Edit a selected group
directly in the channel's Routing section, or use Group display. Saving updates every route sharing
that group without changing the stable routing value, existing keys, prices or rotation rules.
The public identification section is labelled “实时降智监测”; mismatched results display “不符”.

## Public API entry

Set `ApiAddress` to the public inference origin (production: `https://api.mapleai.dev`).
Home snippets, the model catalog, API key endpoints, connection exports and client imports use
`api_address` from `/api/status`. `ServerAddress` remains the console origin for authentication,
OAuth and webhooks. An empty API setting retains the server-address fallback. Tenant status
publishes its own origin for both fields, preserving tenant routing and credentials.

The API hostname uses the existing Cloudflare Tunnel ingress and an exact no-script Worker
route. DNS targets a Tunnel hostname or a verified SaaS edge; it never targets the application
server address. Keep API requests out of edge and browser caches and response buffering disabled.
Carrier-specific DNS requires independently configured carrier pools and a DNS service supporting
ISP routing; a single multi-address DNS record is a shared pool. API DNS remains on the current
proxied Tunnel path until the replacement's TLS, carrier routing and streamed requests pass checks.
These labels do not change the aligned identification schedule.

The root `VERSION` file is the single product-version source, beginning with `2.9.3`. Update it in the release commit and create the matching `v2.9.3`-style tag after validation. Docker builds inject this value into both the frontend and Go backend; Docker image tags and the frontend package version are independent packaging metadata. Preserve the release's full `target.sha` and `org.opencontainers.image.revision` image label to distinguish builds of the same product version. The release entrypoints retain their short-SHA fallback only for historical commits with an empty `VERSION`.

`mapleai-release.sh` is the deployment gate for the existing `new-api` compose service. Install all `mapleai-*.sh` and `mapleai-postgres-config.py` together. Dependencies: Bash, Git, Docker Compose v2 with JSON config output, Python 3, SQLite CLI, GNU coreutils and tar. The entrypoint detects PostgreSQL from the running application's actual `SQL_DSN`; SQLite keeps the following existing procedure.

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

Release and rollback read `SHUTDOWN_TIMEOUT_SECONDS` from the container being stopped. The
Docker stop allowance is twice that per-phase value plus 15 seconds: HTTP/SSE requests drain
first, then deferred background writers flush. An unset or empty value uses 120 seconds per
phase, giving Docker 255 seconds. The target compose receives the corresponding
`stop_grace_period`; this also protects an ordinary compose restart. Rollback always reads the
currently running image's environment, rather than assuming the target's timeout.

`/api/readyz` checks the main and separate log SQL pools with a shared one-second deadline.
Concurrent requests share a check and its one-second cache; a shared main/log pool is pinged
once. The public response is only `{"success":true}` (200) or `{"success":false}` (503), with
`Cache-Control: no-store`. `/api/status` keeps its configuration contract. Release shadows,
cutover verification and the generated Docker healthcheck use readiness. For old-image
rollback only, an explicit 404 permits a bounded database `SELECT 1` followed by the legacy
status check. A failed request or 503 never falls back to configuration-only health.

File logging, including Gin output, rotates at 20 MiB. It retains the current file plus at most
seven closed archives (at most 140 MiB combined for closed files). Only regular
`oneapi-YYYYMMDDhhmmss[-digits].log` files in that application's log directory are eligible;
current files, unrelated files, directories and symlinks are preserved. Each live application
container must have its own log directory. Container stdout retention remains a separate
Docker setting; do not mount several live applications onto the same log directory.

Run the focused local tests without Docker or production access:

```bash
bash deploy/tests/release-test.sh
```

The source guard test uses real local Git commits and reachable refs to check the actual guard function, substituting its fixture minimum without changing the production baseline. The deployment fixture invokes the real shell entrypoints with fake Docker/Git operations and real SQLite backup API behavior. It covers a committed WAL, first shadow failure with production unchanged, post-migration health failure with database/image/environment restoration, explicit manual rollback, wrong-target/tampered-backup/symlink rejection, installation-key mismatch and an unconfirmed stop. It does not certify a production deployment or a real application migration.

The optional Docker drain rehearsal invokes the actual stop helper against a uniquely named
synthetic service, waits for a real 35-second SSE to finish and verifies the subsequent writer
flush and exit status. It publishes only a temporary loopback port and removes only its own
container. It requires a cached Alpine image, Go, Docker Compose and Bash; it does not validate
the production application's migrations or prove that every background operation is bounded.

```bash
python3 deploy/tests/graceful-stop-fixture.py --output /PRIVATE/dockerd-drain-receipt.json
```

## PostgreSQL after the initial database cutover

The initial SQLite-to-PostgreSQL conversion is a separate stopped-writer operation. These scripts require an already running PostgreSQL deployment and never convert it to SQLite for a shadow check. Normal release and rollback keep the same entrypoints:

```bash
/opt/new-api-deploy/mapleai-release.sh EXACT_FULL_MAIN_SHA [TARGET_COMPOSE_JSON]
/opt/new-api-deploy/mapleai-rollback.sh RELEASE_ID
# Online backup with an actual isolated-database restore check; suitable for
# an existing scheduler. This command does not create a schedule or release.
/opt/new-api-deploy/mapleai-postgres-backup.sh
```

The PostgreSQL path requires an exact 40-character commit reachable from `origin/main`. Read-only metadata is loaded from `/opt/new-api-postgres/deploy.env` (override only with `MAPLEAI_POSTGRES_CONFIG`). The file must be owned by the invoking user, mode 600, and contain only these fields, with no quotes or passwords:

```dotenv
MAPLEAI_POSTGRES_CONTAINER=mapleai-postgres
MAPLEAI_POSTGRES_DATABASE=mapleai
MAPLEAI_POSTGRES_ADMIN_USER=mapleai_admin
MAPLEAI_POSTGRES_APP_USER=mapleai_app
MAPLEAI_POSTGRES_HOST=mapleai-postgres
MAPLEAI_POSTGRES_NETWORK=new-api_default
```

PostgreSQL 16 tools run inside that container as OS user `postgres` through its Unix socket, using the configured administrator with `--no-password`. No password is passed on the command line. PostgreSQL must publish no host ports. Its production database must belong to the dedicated application role; that role must have no superuser, database-creation, role-creation, replication or role-membership privileges. Revoke `PUBLIC CONNECT` on that database and allow no other login roles to connect except this application role and the configured administrator. The scripts check these requirements and the actual application's database, host, port and role before backup. Changes to `SQL_DSN`, separate log databases, stable `SESSION_SECRET`, `CRYPTO_SECRET` or `TOTP_ENCRYPTION_KEY` are rejected by this routine release path. Passwords and effective environment remain only in private mode-600 deployment records.

For a release, the online `pg_dump --format custom --create` includes database contents, ownership and ACL metadata. It is restored into a newly created database under a unique temporary role with no production access. The new application image starts only on a temporary `--internal` network shared with PostgreSQL, using this clone's credentials. It cannot send email, webhooks or upstream requests through a production network. No production database is mounted or used as its shadow. A successful health check validates application startup/migration against the clone.

The shadow also inherits configured `Memory`, `MemoryReservation`, `MemorySwap`, `NanoCpus` and `PidsLimit` from the actual running application's Docker `HostConfig`. Existing `no-new-privileges` and `CapDrop` restrictions are carried over; unset limits stay unset. The release never invents a new resource or capability policy. This lets the real isolated startup validate the next image under the budget and privilege restrictions already in use by production.

Before activation, the script stops only `new-api`, verifies the stop, sets the application role `NOLOGIN`, and terminates remaining sessions on its production database. The administrator then makes the final complete dump and proves that exact dump can restore into a fresh isolated database. Only after checksums and the rollback point are durable does the script publish the immutable new image and frozen environment, restore `LOGIN` and start `new-api`. Automatic and manual rollback fence writers again and restore the saved database with `pg_restore --clean --create`, then restore the old image, environment and optional `.env`. If restoration fails the application role stays fenced, rather than serving a partial restore. The Tunnel and PostgreSQL services remain running throughout.

PostgreSQL release records use `before.pgdump`; online backup records use `backup.pgdump` and receive a `verified` marker only after successful restoration. Backups are transactional snapshots taken without stopping the app, have their own private records and checksums, and do not alter the current-release pointer. Retention and off-host storage belong to the existing operator backup policy. A release rollback discards writes made after the selected cutover snapshot; use its release identifier deliberately. Never publish these records or container logs containing secrets.

PostgreSQL stdout needs its own Docker log policy. The example compose sets `json-file` with
`max-size: 20m` and `max-file: 3`; the private production PostgreSQL compose must receive the
same setting independently. Generate a private review file from its resolved JSON without
changing the live service:

```bash
umask 077
docker compose -f /PRIVATE/postgres-compose.yml config --format json > /PRIVATE/postgres-resolved.json
python3 deploy/prepare-postgres-log-rotation.py /PRIVATE/postgres-resolved.json /PRIVATE/postgres-log-review.json --service postgres
```

The generator refuses to overwrite an existing output, escapes literal dollar signs for
compose reload and changes only that service's logging section. Its receipt contains no
environment values and reports `applied: false`. Inspect the private diff before applying.
Docker log-driver changes require recreating PostgreSQL; schedule this separately with the
existing backup and maintenance process. Routine application release never restarts the
database or Tunnel. Do not use `compose down` to apply it.

Run the real PostgreSQL regression against a dedicated synthetic PostgreSQL 16.16 container with no published ports:

```bash
docker run -d --name mapleai-release-postgres-fixture \
  -e POSTGRES_HOST_AUTH_METHOD=trust postgres:16.16
MAPLEAI_TEST_PG_CONTAINER=mapleai-release-postgres-fixture \
  bash deploy/tests/postgres-release-test.sh
docker rm -f mapleai-release-postgres-fixture
```

Wait for `pg_isready` before running the tests. The workflow `postgres-release-regression.yml` supplies this isolated service and runs both SQLite and PostgreSQL fixtures. The PostgreSQL engine, role fencing, temporary internal networks, dump and restore are real; Git/image builds and the application process are controlled fixtures. It covers schema/data/sequence/ACL restoration, a shadow with no production privileges, final snapshot fencing, health-failure rollback, manual rollback and tamper rejection, an unconfirmed stop, stable-key rejection, and an online backup restored without stopping production. Actual application migrations are separately validated by the release shadow and the database compatibility CI.
