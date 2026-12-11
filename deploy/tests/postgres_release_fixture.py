"""Real PostgreSQL 16 dump/restore with controlled Docker application fixtures.

The database, role SQL, pg_dump, pg_restore and isolated Docker network are real.
Only Git/image building and the app process/health are substituted. All DB rows,
keys and credentials are synthetic; the fixture requires its own PG container.
"""
import json
import os
import pathlib
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
import urllib.parse

from release_fixture import KEY, NEW, OLD, SECRET, SHA, native

HERE = pathlib.Path(__file__).resolve()
RUNTIME = {'Memory': 2147483648, 'MemoryReservation': 805306368, 'MemorySwap': 2684354560, 'NanoCpus': 2000000000, 'PidsLimit': 256, 'SecurityOpt': ['no-new-privileges:true'], 'CapDrop': ['ALL']}
RUNTIME_ARGS = ['--memory', '2147483648', '--memory-reservation', '805306368', '--memory-swap', '2684354560', '--pids-limit', '256', '--cpus', '2.000000000', '--security-opt', 'no-new-privileges:true', '--cap-drop', 'ALL']


def docker(args, **kwargs):
    return subprocess.run([os.environ['MAPLEAI_REAL_DOCKER'], *args], check=True, **kwargs)


def sql(query, database='postgres', role='postgres'):
    result = docker(['exec', '-i', '--user', 'postgres', os.environ['MAPLEAI_TEST_PG_CONTAINER'], 'psql', '-X', '-At', '--no-password', '--username', role, '--dbname', database, '--set', 'ON_ERROR_STOP=1'], input=query, capture_output=True, text=True)
    return result.stdout.strip()


def tool_main(tool, args):
    root = pathlib.Path(os.environ['FIXTURE_ROOT'])
    path = root / 'docker.json'
    state = json.loads(path.read_text())
    with (root / 'calls.jsonl').open('a') as log:
        log.write(json.dumps([tool] + args) + '\n')
    if tool == 'git':
        args = args[2:]
        if args[0] == 'rev-parse':
            print(SHA)
        elif args[0] == 'archive':
            with tarfile.open(fileobj=sys.stdout.buffer, mode='w|') as archive:
                archive.add(root / 'src/VERSION', arcname='VERSION')
        return 0
    if tool != 'docker':
        return 1
    container = os.environ['MAPLEAI_TEST_PG_CONTAINER']
    # Actual PostgreSQL operations, including backup, restore and fencing.
    if args[0] == 'exec' and 'pg_dump' in args and state.get('stopped'):
        role = os.environ['MAPLEAI_POSTGRES_APP_USER']
        assert sql(f"SELECT rolcanlogin FROM pg_roles WHERE rolname='{role}'") == 'f'
        blocked = subprocess.run([os.environ['MAPLEAI_REAL_DOCKER'], 'exec', container, 'psql', '-X', '--no-password', '-h', '127.0.0.1', '-U', role, '-d', os.environ['MAPLEAI_POSTGRES_DATABASE'], '-c', 'SELECT 1'], capture_output=True, text=True)
        assert blocked.returncode != 0 and 'not permitted to log in' in blocked.stderr
    if args[0] == 'network' or (args[0] == 'exec' and container in args):
        return subprocess.run([os.environ['MAPLEAI_REAL_DOCKER'], *args]).returncode
    if args[0] == 'inspect' and args[1] == container:
        return subprocess.run([os.environ['MAPLEAI_REAL_DOCKER'], *args]).returncode
    if args[0] == 'inspect':
        if state.get('absent'):
            return 1
        if '--format' in args:
            print(str(state['running']).lower() if 'State.Running' in args[-1] else state['image'])
        else:
            print(json.dumps([{'Image': state['image'], 'State': {'Running': state['running']}, 'HostConfig': state.get('runtime', RUNTIME), 'Config': {'Env': [k + '=' + v for k, v in state['env'].items()], 'Labels': {'com.docker.compose.service': 'new-api', 'com.docker.compose.project': 'fixture'}}, 'NetworkSettings': {'Networks': {os.environ['MAPLEAI_POSTGRES_NETWORK']: {}}}}]))
    elif args[0] in ('image', 'build'):
        state['built'] = True
        print(NEW)
    elif args[0] == 'compose':
        config = pathlib.Path(native(args[args.index('-f') + 1]))
        if 'config' in args:
            print(config.read_text())
            return 0
        assert args[-1] == 'new-api' and 'down' not in args
        if 'stop' in args:
            state['stopped'] = True
            if not state.get('unconfirmed_stop'):
                state['running'] = False
        elif 'up' in args:
            state.pop('absent', None)
            assert '--no-deps' in args and '--no-build' in args
            config = json.loads(config.read_text().replace('$$', '$'))
            state['image'] = config['services']['new-api']['image']
            state['env'] = config['services']['new-api']['environment']
            state['running'] = True
            database = os.environ['MAPLEAI_POSTGRES_DATABASE']
            role = os.environ['MAPLEAI_POSTGRES_APP_USER']
            assert sql(f"SELECT rolcanlogin FROM pg_roles WHERE rolname='{role}'") == 't'
            if state['image'] == NEW:
                sql("CREATE TABLE IF NOT EXISTS sealed_auth(value text); INSERT INTO sealed_auth VALUES ('new-schema'); UPDATE payload SET value='migrated-'||id", database, role)
    elif args[0] == 'run':
        runtime = args[args.index('--env-file') + 2:args.index('--mount')]
        assert runtime == (RUNTIME_ARGS if state.get('runtime', RUNTIME) else [])
        if state.get('runtime_probe'):
            image = docker(['inspect', container, '--format', '{{.Image}}'], capture_output=True, text=True).stdout.strip()
            # Exercise the actual Linux runtime with the inherited budget and
            # privilege flags; the full application remains the release shadow's
            # responsibility rather than a mocked health claim in this fixture.
            probe = docker(['run', '--rm', '--network', 'none', *runtime, '--user', 'postgres', '--entrypoint', '/bin/sh', image, '-c', 'grep -E "^(NoNewPrivs|CapBnd):" /proc/self/status'], capture_output=True, text=True)
            assert re.search(r'NoNewPrivs:\s+1', probe.stdout)
            assert re.search(r'CapBnd:\s+0+', probe.stdout)
            state['runtime_verified'] = True
        network = args[args.index('--network') + 1]
        inspected = docker(['network', 'inspect', network], capture_output=True, text=True)
        assert json.loads(inspected.stdout)[0]['Internal'] is True
        env_file = pathlib.Path(native(args[args.index('--env-file') + 1]))
        env = dict(line.split('=', 1) for line in env_file.read_text().splitlines())
        dsn = urllib.parse.urlsplit(env['SQL_DSN'])
        database, role = dsn.path[1:], dsn.username
        assert database != os.environ['MAPLEAI_POSTGRES_DATABASE'] and role == database
        assert env['NODE_TYPE'] == 'master' and env['REDIS_CONN_STRING'] == ''
        assert env['TOTP_ENCRYPTION_KEY'] == KEY and env['SESSION_SECRET'] == SECRET
        assert sql(f"SELECT has_database_privilege(current_user, '{os.environ['MAPLEAI_POSTGRES_DATABASE']}', 'CONNECT')", database, role) == 'f'
        assert sql("SELECT string_agg(value, ',' ORDER BY id) FROM payload", database, role) == 'original,committed'
        sql("CREATE TABLE shadow_migration(value text); UPDATE payload SET value='shadow-only-'||id", database, role)
        assert sql("SELECT to_regclass('shadow_migration') IS NULL", os.environ['MAPLEAI_POSTGRES_DATABASE']) == 't'
        state['shadow_isolated'] = True
        print('fixture-shadow')
    elif args[0] == 'exec':
        if args[1].startswith('mapleai-shadow-') and state.get('shadow_fail'):
            return 1
        if args[1] == 'new-api' and state['image'] == NEW and state.get('health_fail'):
            return 1
        if args[1] == 'new-api' and args[-1].endswith('/api/readyz'):
            status = state.get('readiness_status', {}).get(state['image'], 200)
            if status != 200:
                print(f'  HTTP/1.1 {status} Unavailable', file=sys.stderr)
                print('{"success":false}')
                return 1
        print('{"success":true}')
    elif args[0] not in ('rm', 'ps'):
        return 1
    path.write_text(json.dumps(state))
    return 0


class PostgresReleaseTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='mapleai-pg-release-')
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name)
        for name in ('app', 'src', 'bin'):
            (self.root / name).mkdir()
        suffix = re.sub('[^a-z0-9]', '', self.root.name)[-12:]
        self.database = 'fixture_prod_' + suffix
        self.role = 'fixture_app_' + suffix
        self.container = os.environ['MAPLEAI_TEST_PG_CONTAINER']
        self.network = next(iter(json.loads(docker(['inspect', self.container], capture_output=True, text=True).stdout)[0]['NetworkSettings']['Networks']))
        self.addCleanup(self.drop_database)
        sql(f'CREATE ROLE "{self.role}" LOGIN; CREATE DATABASE "{self.database}" OWNER "{self.role}"; REVOKE ALL ON DATABASE "{self.database}" FROM PUBLIC;')
        sql("CREATE TABLE payload(id bigserial PRIMARY KEY, value text NOT NULL UNIQUE); INSERT INTO payload(value) VALUES ('original'),('committed'); CREATE SCHEMA audit; CREATE TABLE audit.events(id integer PRIMARY KEY, evidence bytea); INSERT INTO audit.events VALUES(1,decode('0001ff','hex'));", self.database, self.role)
        self.original = self.snapshot()
        (self.root / 'src/VERSION').write_text('fixture-version\n')
        self.env = {'SESSION_SECRET': SECRET, 'TOTP_ENCRYPTION_KEY': KEY, 'SQL_DSN': f'postgresql://{self.role}:synthetic_password@{self.container}:5432/{self.database}?sslmode=disable'}
        self.config = {'name': 'fixture', 'services': {'new-api': {'image': OLD, 'environment': self.env}, 'tunnel': {'image': 'fixture-tunnel'}}}
        (self.root / 'app/compose.yml').write_text(json.dumps(self.config).replace('$', '$$'))
        (self.root / 'app/.env').write_text('PRIVATE_ENV=original$literal\n')
        self.write_state({'image': OLD, 'env': self.env, 'running': True})
        self.process_env = os.environ | {'FIXTURE_ROOT': str(self.root), 'MAPLEAI_APP': str(self.root / 'app'), 'MAPLEAI_STATE': str(self.root / 'state'), 'MAPLEAI_SRC': str(self.root / 'src'), 'MAPLEAI_TEST_PYTHON': sys.executable, 'MAPLEAI_TEST_DRIVER': str(HERE), 'MAPLEAI_HEALTH_ATTEMPTS': '1', 'MAPLEAI_HEALTH_INTERVAL': '0', 'MAPLEAI_POSTGRES_CONFIG': str(self.root / 'deploy.env'), 'MAPLEAI_POSTGRES_DATABASE': self.database, 'MAPLEAI_POSTGRES_APP_USER': self.role, 'MAPLEAI_POSTGRES_NETWORK': self.network}
        # Do not export CONTAINER: entrypoint must detect PG from actual app DSN.
        self.process_env.pop('MAPLEAI_POSTGRES_CONTAINER', None)
        values = {'CONTAINER': self.container, 'DATABASE': self.database, 'ADMIN_USER': 'postgres', 'APP_USER': self.role, 'HOST': self.container, 'NETWORK': self.network}
        metadata = self.root / 'deploy.env'
        metadata.write_text(''.join('MAPLEAI_POSTGRES_' + key + '=' + value + '\n' for key, value in values.items()), newline='\n')
        metadata.chmod(0o600)
        for name in ('git', 'docker', 'python3'):
            path = self.root / 'bin' / name
            command = '"$MAPLEAI_TEST_PYTHON" "$@"' if name == 'python3' else '"$MAPLEAI_TEST_PYTHON" "$MAPLEAI_TEST_DRIVER" ' + name + ' "$@"'
            path.write_text('#!/usr/bin/env bash\nexec ' + command + '\n')
            path.chmod(0o755)

    def drop_database(self):
        sql(f'DROP DATABASE IF EXISTS "{self.database}" WITH (FORCE); DROP ROLE IF EXISTS "{self.role}";')

    def snapshot(self):
        return sql("SELECT id,value FROM payload ORDER BY id; SELECT last_value FROM payload_id_seq; SELECT id,encode(evidence,'hex') FROM audit.events; SELECT to_regclass('sealed_auth') IS NULL; SELECT pg_get_userbyid(datdba),datacl FROM pg_database WHERE datname=current_database();", self.database)

    def state(self):
        return json.loads((self.root / 'docker.json').read_text())

    def write_state(self, state):
        (self.root / 'docker.json').write_text(json.dumps(state))

    def run_script(self, name, *args):
        command = 'fixture="$FIXTURE_ROOT"; script="$MAPLEAI_SCRIPT"; if command -v cygpath >/dev/null; then fixture=$(cygpath -u "$fixture"); script=$(cygpath -u "$script"); fi; export PATH="$fixture/bin:$PATH"; exec bash "$script" "$@"'
        env = self.process_env | {'MAPLEAI_SCRIPT': str(HERE.parents[1] / name)}
        return subprocess.run([os.environ.get('MAPLEAI_TEST_BASH', 'bash'), '-c', command, 'fixture', *args], env=env, capture_output=True, text=True)

    def record(self):
        return next(path for path in (self.root / 'state').iterdir() if path.is_dir() and path.name != '.lock')

    def release(self):
        return self.run_script('mapleai-release.sh', SHA)

    def assert_private(self, result):
        output = result.stdout + result.stderr
        for value in (SECRET, KEY, 'synthetic_password', str(self.root)):
            self.assertNotIn(value, output)
        self.assertNotIn('synthetic_password', self.record().joinpath('operations.log').read_text())

    def test_real_dump_isolated_schema_and_exact_manual_rollback(self):
        result = self.release()
        self.assertEqual(result.returncode, 0, result.stderr + self.record().joinpath('operations.log').read_text())
        record = self.record()
        self.assertTrue(self.state()['shadow_isolated'])
        self.assertTrue((record / 'committed').exists())
        self.assertTrue((record / 'before.pgdump').read_bytes().startswith(b'PGDMP'))
        self.assertNotEqual(self.snapshot(), self.original)
        backup = (record / 'before.pgdump').read_bytes()
        (record / 'before.pgdump').write_bytes(backup + b'tampered')
        rejected = self.run_script('mapleai-rollback.sh', record.name)
        self.assertNotEqual(rejected.returncode, 0)
        self.assertEqual(self.state()['image'], NEW)
        (record / 'before.pgdump').write_bytes(backup)
        (self.root / 'app/.env').write_text('changed\n')
        restored = self.run_script('mapleai-rollback.sh', record.name)
        self.assertEqual(restored.returncode, 0, restored.stderr + self.root.joinpath('state/rollback.log').read_text())
        self.assertEqual(self.snapshot(), self.original)
        self.assertEqual(self.state()['image'], OLD)
        self.assertEqual(self.state()['env'], self.env)
        self.assertEqual((self.root / 'app/.env').read_text(), 'PRIVATE_ENV=original$literal\n')
        self.assert_private(result)
        self.assert_private(restored)

    def test_health_failure_restores_exact_database_and_role_login(self):
        self.write_state(self.state() | {'health_fail': True})
        failed = self.release()
        self.assertNotEqual(failed.returncode, 0)
        self.assertEqual(self.snapshot(), self.original)
        self.assertEqual(self.state()['image'], OLD)
        self.assertEqual(self.state()['env'], self.env)
        self.assertEqual(sql(f"SELECT rolcanlogin FROM pg_roles WHERE rolname='{self.role}'"), 't')
        self.assertTrue((self.record() / 'rolled-back').exists())
        self.assert_private(failed)

    def test_rollback_restores_when_application_container_is_absent(self):
        result = self.release()
        self.assertEqual(result.returncode, 0, result.stderr + self.record().joinpath('operations.log').read_text())
        self.write_state(self.state() | {'absent': True, 'running': False})
        restored = self.run_script('mapleai-rollback.sh', self.record().name)
        self.assertEqual(restored.returncode, 0, restored.stderr + self.root.joinpath('state/rollback.log').read_text())
        self.assertEqual(self.snapshot(), self.original)
        self.assertEqual(self.state()['image'], OLD)

    def test_shadow_failure_never_stops_or_changes_production(self):
        self.write_state(self.state() | {'shadow_fail': True})
        failed = self.release()
        self.assertNotEqual(failed.returncode, 0)
        self.assertEqual(self.snapshot(), self.original)
        self.assertNotIn('stopped', self.state())
        self.assertFalse((self.record() / 'before.pgdump').exists())
        self.assert_private(failed)

    def test_unconfirmed_stop_never_takes_final_dump(self):
        self.write_state(self.state() | {'unconfirmed_stop': True})
        failed = self.release()
        self.assertNotEqual(failed.returncode, 0)
        self.assertEqual(self.snapshot(), self.original)
        self.assertFalse((self.record() / 'before.pgdump').exists())
        self.assertEqual(sql(f"SELECT rolcanlogin FROM pg_roles WHERE rolname='{self.role}'"), 't')
        self.assert_private(failed)

    def test_changed_stable_key_is_rejected_before_build(self):
        target = json.loads(json.dumps(self.config))
        target['services']['new-api']['environment']['SESSION_SECRET'] = 'changed'
        path = self.root / 'target.json'
        path.write_text(json.dumps(target).replace('$', '$$'))
        path.chmod(0o600)
        rejected = self.run_script('mapleai-release.sh', SHA, str(path))
        self.assertNotEqual(rejected.returncode, 0)
        self.assertEqual(self.snapshot(), self.original)
        self.assertNotIn('built', self.state())
        self.assert_private(rejected)

    def test_online_backup_restores_clone_without_stopping_or_releasing(self):
        result = self.run_script('mapleai-postgres-backup.sh')
        self.assertEqual(result.returncode, 0, result.stderr + self.record().joinpath('operations.log').read_text())
        self.assertTrue((self.record() / 'verified').exists())
        self.assertTrue((self.record() / 'backup.pgdump').read_bytes().startswith(b'PGDMP'))
        self.assertEqual(self.snapshot(), self.original)
        self.assertNotIn('built', self.state())
        self.assertNotIn('stopped', self.state())
        self.assertFalse((self.root / 'state/current').exists())
        self.assert_private(result)

    def test_pg_detection_requires_metadata_instead_of_sqlite_fallback(self):
        (self.root / 'deploy.env').unlink()
        result = self.release()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.snapshot(), self.original)
        self.assertNotIn('built', self.state())
        self.assertNotIn('stopped', self.state())
        self.assertIn('PostgreSQL metadata', result.stderr)

    def test_manual_rollback_unconfirmed_stop_preserves_newer_rows(self):
        result = self.release()
        self.assertEqual(result.returncode, 0, result.stderr + self.record().joinpath('operations.log').read_text())
        sql("INSERT INTO payload(value) VALUES ('post-release')", self.database, self.role)
        self.write_state(self.state() | {'unconfirmed_stop': True})
        failed = self.run_script('mapleai-rollback.sh', self.record().name)
        self.assertNotEqual(failed.returncode, 0)
        self.assertEqual(sql("SELECT value FROM payload ORDER BY id DESC LIMIT 1", self.database), 'post-release')
        self.assertEqual(self.state()['image'], NEW)
        self.assertEqual(sql(f"SELECT rolcanlogin FROM pg_roles WHERE rolname='{self.role}'"), 't')

    def test_shadow_inherits_runtime_budget_and_privilege_restrictions(self):
        self.write_state(self.state() | {'runtime_probe': True})
        result = self.release()
        self.assertEqual(result.returncode, 0, result.stderr + self.record().joinpath('operations.log').read_text())
        self.assertTrue(self.state()['runtime_verified'])

    def test_unconfigured_runtime_budget_does_not_invent_limits(self):
        self.write_state(self.state() | {'runtime': {}})
        result = self.release()
        self.assertEqual(result.returncode, 0, result.stderr + self.record().joinpath('operations.log').read_text())
        self.assertEqual((self.record() / 'shadow.runtime.args').read_bytes(), b'')

    def test_legacy_rollback_checks_database_and_running_shutdown_budget(self):
        self.env['SHUTDOWN_TIMEOUT_SECONDS'] = '45'
        self.config['services']['new-api']['environment'] = self.env
        (self.root / 'app/compose.yml').write_text(json.dumps(self.config).replace('$', '$$'))
        self.write_state(self.state() | {'env': self.env})
        result = self.release()
        self.assertEqual(result.returncode, 0, result.stderr)
        target = json.loads((self.record() / 'target.compose.json').read_text())['services']['new-api']
        self.assertEqual(target['stop_grace_period'], '105s')
        self.assertIn('/api/readyz', target['healthcheck']['test'][1])
        self.write_state(self.state() | {'readiness_status': {OLD: 404}})
        restored = self.run_script('mapleai-rollback.sh', self.record().name)
        self.assertEqual(restored.returncode, 0, restored.stderr)
        calls = [json.loads(line) for line in (self.root / 'calls.jsonl').read_text().splitlines()]
        stops = [args[args.index('--timeout') + 1] for args in calls if args[:2] == ['docker', 'compose'] and 'stop' in args]
        self.assertEqual(stops, ['105', '105'])
        self.assertTrue(any(args[:2] == ['docker', 'exec'] and self.container in args and args[-1] == 'SELECT 1' for args in calls))
        self.assertTrue(any(args[:2] == ['docker', 'exec'] and args[-1].endswith('/api/status') for args in calls))


if __name__ == '__main__':
    if len(sys.argv) > 1 and sys.argv[1] in ('git', 'docker'):
        sys.exit(tool_main(sys.argv[1], sys.argv[2:]))
    if not os.environ.get('MAPLEAI_TEST_PG_CONTAINER'):
        sys.exit('Set MAPLEAI_TEST_PG_CONTAINER to a dedicated PostgreSQL 16.16 fixture container.')
    os.environ.setdefault('MAPLEAI_REAL_DOCKER', shutil.which('docker'))
    print('Real PostgreSQL fixture version: ' + sql('SHOW server_version'), flush=True)
    assert sql('SHOW server_version_num') == '160016', 'Use PostgreSQL 16.16 for this release fixture.'
    unittest.main(verbosity=2)
