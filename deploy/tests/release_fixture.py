"""Exercise the shell entrypoints with fake Docker/Git and real SQLite backups."""
import json
from contextlib import closing
import os
import pathlib
import re
import shlex
import sqlite3
import subprocess
import sys
import tarfile
import tempfile
import unittest

SHA = "1" * 40
OLD = "sha256:" + "a" * 64
NEW = "sha256:" + "b" * 64
KEY = "0123456789abcdef" * 4
SECRET = "fixture-session$preserved"
HERE = pathlib.Path(__file__).resolve()


def native(value):
    if os.name == "nt" and re.match(r"^/[a-zA-Z]/", value):
        return value[1] + ":" + value[2:]
    return value


def tool_main(tool, args):
    root = pathlib.Path(os.environ["FIXTURE_ROOT"])
    state_path = root / "docker.json"
    state = json.loads(state_path.read_text())
    with (root / "calls.jsonl").open("a") as log:
        # Arguments can contain secrets: this stays inside the temporary fixture.
        log.write(json.dumps([tool] + args) + "\n")
    if tool == "git":
        args = args[2:]  # -C CHECKOUT
        if args[0] == "rev-parse":
            print(SHA)
        elif args[0] == "archive":
            with tarfile.open(fileobj=sys.stdout.buffer, mode="w|") as archive:
                archive.add(root / "src/VERSION", arcname="VERSION")
        return 0
    if tool == "sqlite3":
        db = sqlite3.connect(native(args[0]))
        query = args[1]
        if query.startswith(".backup "):
            target = sqlite3.connect(native(shlex.split(query)[1]))
            db.backup(target)
            target.close()
        else:
            for row in db.execute(query):
                print("|".join(str(value) for value in row))
        db.close()
        return 0
    if tool != "docker":
        return 1
    if args[0] == "inspect":
        if state.get('absent'):
            return 1
        if "--format" not in args:
            print(json.dumps([{
                "Image": state["image"], "State": {"Running": state["running"]},
                "Mounts": [{"Type": "bind", "Source": str(root / "app/data"), "Destination": "/data"}],
                "Config": {"Env": [key + "=" + value for key, value in state["env"].items()],
                           "Labels": {"com.docker.compose.service": "new-api", "com.docker.compose.project": "fixture"}},
            }]))
        elif "State.Running" in args[-1]:
            print(str(state["running"]).lower())
        else:
            print(state["image"])
    elif args[0] == "image":
        print(NEW)
    elif args[0] == "build":
        print(NEW)
    elif args[0] == "compose":
        config = pathlib.Path(native(args[args.index("-f") + 1]))
        if "config" in args:
            print(config.read_text())
            return 0
        assert args[-1] == "new-api", "Only the application service may change"
        assert "down" not in args, "Tunnel must remain running"
        if "stop" in args:
            if state.get("unconfirmed_stop"):
                return 0
            state["running"] = False
        elif "up" in args:
            state.pop('absent', None)
            assert "--no-deps" in args and "--no-build" in args
            config = json.loads(config.read_text().replace("$$", "$"))
            state["image"] = config["services"]["new-api"]["image"]
            state["env"] = config["services"]["new-api"]["environment"]
            state["running"] = True
            if state["image"] == NEW:
                with closing(sqlite3.connect(root / "app/data/one-api.db")) as db, db:
                    db.execute("CREATE TABLE IF NOT EXISTS sealed_auth(value TEXT)")
                    db.execute("INSERT INTO sealed_auth VALUES ('new-key-schema')")
                    db.execute("UPDATE payload SET value='migrated'")
            else:
                assert not (root / "app/data/one-api.db-wal").exists()
                assert not (root / "app/data/one-api.db-shm").exists()
        state_path.write_text(json.dumps(state))
    elif args[0] == "run":
        assert args[args.index("--network") + 1] == "none"
        mounts = [args[index + 1] for index, value in enumerate(args) if value == "--mount"]
        assert len(mounts) == 2 and all("shadow" in value for value in mounts)
        assert all(str(root / "app/data") not in value for value in mounts)
        env_path = pathlib.Path(native(args[args.index("--env-file") + 1]))
        env = dict(line.split("=", 1) for line in env_path.read_text().splitlines())
        assert env["NODE_TYPE"] == "master" and env["REDIS_CONN_STRING"] == ""
        assert env["TOTP_ENCRYPTION_KEY"] == KEY and env["SESSION_SECRET"] == SECRET
        shadow_db = pathlib.Path(re.search(r"src=(.*),dst=/data", mounts[0])[1]) / "one-api.db"
        shadow_db = pathlib.Path(native(str(shadow_db)))
        with closing(sqlite3.connect(shadow_db)) as db, db:
            db.execute("CREATE TABLE shadow_migration(value TEXT)")
        print("fixture-shadow")
    elif args[0] == "exec":
        if args[1].startswith("mapleai-shadow-") and state.get("shadow_fail"):
            return 1
        if args[1] == "new-api" and state["image"] == NEW and state.get("health_fail"):
            return 1
        if args[1] == "new-api" and args[-1].endswith("/api/readyz"):
            status = state.get("readiness_status", {}).get(state["image"], 200)
            if status != 200:
                print(f"  HTTP/1.1 {status} Unavailable", file=sys.stderr)
                print('{"success":false}')
                return 1
        print('{"success":true}')
    elif args[0] in ("rm", "logs", "ps"):
        pass
    else:
        return 1
    return 0


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="mapleai-shell-")
        self.addCleanup(self.temp.cleanup)
        self.root = pathlib.Path(self.temp.name)
        (self.root / "app/data").mkdir(parents=True)
        (self.root / "src").mkdir()
        (self.root / "src/VERSION").write_text("fixture-version\n")
        (self.root / "bin").mkdir()
        self.db = self.root / "app/data/one-api.db"
        # Crash a committed WAL writer. A byte-copy of only the main file loses
        # this second row; the release shell's .backup must retain it.
        subprocess.run([sys.executable, "-c", "import os,sqlite3,sys; d=sqlite3.connect(sys.argv[1]); d.execute('PRAGMA journal_mode=WAL'); d.execute('CREATE TABLE payload(value TEXT)'); d.execute(\"INSERT INTO payload VALUES ('original')\"); d.commit(); d.execute(\"INSERT INTO payload VALUES ('wal-committed')\"); d.commit(); os._exit(0)", str(self.db)], check=True)
        self.assertTrue(pathlib.Path(str(self.db) + "-wal").exists())
        self.env = {"SESSION_SECRET": SECRET, "TZ": "UTC"}
        self.config = {"name": "fixture", "services": {"new-api": {"image": OLD, "environment": self.env, "volumes": [{"type": "bind", "source": str(self.root / "app/data"), "target": "/data"}]}, "tunnel": {"image": "fixture-tunnel"}}}
        (self.root / "app/compose.yml").write_text(json.dumps(self.config).replace('$', '$$'))
        self.target = json.loads(json.dumps(self.config))
        self.target["services"]["new-api"]["environment"]["TOTP_ENCRYPTION_KEY"] = KEY
        self.target_path = self.root / "target.compose.json"
        self.target_path.write_text(json.dumps(self.target).replace('$', '$$'))
        self.target_path.chmod(0o600)
        (self.root / "app/.env").write_text("PRIVATE_ENV=original$literal\n")
        self.write_state({"image": OLD, "running": True, "env": self.env, "tunnel": "untouched"})
        shell = os.environ.get("MAPLEAI_TEST_BASH", "bash")
        self.shell = shell
        self.process_env = os.environ | {
            "FIXTURE_ROOT": str(self.root), "MAPLEAI_APP": str(self.root / "app"),
            "MAPLEAI_STATE": str(self.root / "state"), "MAPLEAI_SRC": str(self.root / "src"),
            "MAPLEAI_TEST_PYTHON": sys.executable, "MAPLEAI_TEST_DRIVER": str(HERE),
            "MAPLEAI_HEALTH_ATTEMPTS": "1", "MAPLEAI_HEALTH_INTERVAL": "0",
        }
        for name in ("git", "docker", "sqlite3", "python3"):
            path = self.root / "bin" / name
            mode = '"$MAPLEAI_TEST_PYTHON" "$@"' if name == "python3" else '"$MAPLEAI_TEST_PYTHON" "$MAPLEAI_TEST_DRIVER" ' + name + ' "$@"'
            path.write_text("#!/usr/bin/env bash\nexec " + mode + "\n")
            path.chmod(0o755)

    def write_state(self, state):
        (self.root / "docker.json").write_text(json.dumps(state))

    def state(self):
        return json.loads((self.root / "docker.json").read_text())

    def run_script(self, name, *args):
        # Set PATH inside Bash: Windows PATH separators differ from POSIX.
        command = 'fixture="$FIXTURE_ROOT"; script="$MAPLEAI_SCRIPT"; if command -v cygpath >/dev/null; then fixture=$(cygpath -u "$fixture"); script=$(cygpath -u "$script"); fi; export PATH="$fixture/bin:$PATH"; exec bash "$script" "$@"'
        env = self.process_env | {"MAPLEAI_SCRIPT": str(HERE.parents[1] / name)}
        return subprocess.run([self.shell, "-c", command, "fixture", *args], env=env, capture_output=True, text=True)

    def release(self):
        return self.run_script("mapleai-release.sh", "main", str(self.target_path))

    def record(self):
        return next(path for path in (self.root / "state").iterdir() if path.is_dir() and path.name != ".lock")

    def assert_old_database(self):
        with closing(sqlite3.connect(self.db)) as db, db:
            self.assertEqual(db.execute("SELECT value FROM payload ORDER BY rowid").fetchall(), [("original",), ("wal-committed",)])
            self.assertIsNone(db.execute("SELECT 1 FROM sqlite_master WHERE name='sealed_auth'").fetchone())

    def assert_private_console(self, result):
        self.assertNotIn(str(self.root), result.stdout + result.stderr)
        self.assertNotIn(SECRET, result.stdout + result.stderr)
        self.assertNotIn(KEY, result.stdout + result.stderr)

    def test_shadow_failure_preserves_first_production_database(self):
        self.write_state(self.state() | {"shadow_fail": True})
        result = self.release()
        self.assertNotEqual(result.returncode, 0)
        self.assert_old_database()
        self.assertEqual(self.state()["image"], OLD)
        self.assertFalse((self.record() / "before.sqlite").exists())
        calls = (self.root / "calls.jsonl").read_text()
        self.assertNotIn('"stop"', calls)
        self.assert_private_console(result)

    def test_failed_migration_startup_restores_database_image_and_key_env(self):
        self.write_state(self.state() | {"health_fail": True})
        result = self.release()
        self.assertNotEqual(result.returncode, 0)
        self.assert_old_database()
        self.assertEqual(self.state()["image"], OLD)
        self.assertEqual(self.state()["env"], self.env)
        self.assertEqual(self.state()["tunnel"], "untouched")
        self.assertTrue((self.record() / "rolled-back").exists())
        self.assertFalse((self.root / "state/current").exists())
        self.assert_private_console(result)

    def test_manual_rollback_rejects_wrong_target_and_restores_exact_snapshot(self):
        result = self.release()
        self.assertEqual(result.returncode, 0, result.stderr + self.record().joinpath("operations.log").read_text())
        record = self.record()
        self.assertEqual((record / "target.sha").read_text().strip(), SHA)
        self.assertTrue((record / "committed").exists())
        wrong = self.run_script("mapleai-rollback.sh", "../other")
        self.assertNotEqual(wrong.returncode, 0)
        self.assertEqual(self.state()["image"], NEW)
        before = record.joinpath("before.sqlite").read_bytes()
        record.joinpath("before.sqlite").write_bytes(before + b"tampered")
        rejected = self.run_script("mapleai-rollback.sh", record.name)
        self.assertNotEqual(rejected.returncode, 0)
        self.assertEqual(self.state()["image"], NEW)
        record.joinpath("before.sqlite").write_bytes(before)
        if os.name != "nt":
            external = self.root / "unrelated.env"
            external.write_text("unchanged")
            self.root.joinpath("app/.env").unlink()
            self.root.joinpath("app/.env").symlink_to(external)
            symlink = self.run_script("mapleai-rollback.sh", record.name)
            self.assertNotEqual(symlink.returncode, 0)
            self.assertEqual(self.state()["image"], NEW)
            self.assertEqual(external.read_text(), "unchanged")
            self.root.joinpath("app/.env").unlink()
        (self.root / "app/.env").write_text("PRIVATE_ENV=changed\n")
        rolled = self.run_script("mapleai-rollback.sh", record.name)
        self.assertEqual(rolled.returncode, 0, rolled.stderr + self.root.joinpath("state/rollback.log").read_text())
        self.assert_old_database()
        self.assertEqual(self.state()["env"], self.env)
        self.assertEqual(self.state()["image"], OLD)
        self.assertEqual((self.root / "app/.env").read_text(), "PRIVATE_ENV=original$literal\n")
        self.assert_private_console(result)
        self.assert_private_console(rolled)
        if os.name != "nt":
            for name in ("before.sqlite", "previous.env", "rollback.compose.json", "previous.dotenv", "target.sha"):
                self.assertEqual(record.joinpath(name).stat().st_mode & 0o777, 0o600)

    def test_fallback_key_mismatch_stops_before_build_or_database_mutation(self):
        with closing(sqlite3.connect(self.db)) as db, db:
            db.execute("CREATE TABLE auth_data_secrets(key TEXT, value TEXT)")
            db.execute("INSERT INTO auth_data_secrets VALUES ('totp_encryption_key', ?)", ("f" * 64,))
        result = self.release()
        self.assertNotEqual(result.returncode, 0)
        self.assert_old_database()
        self.assertEqual(self.state()["image"], OLD)
        self.assertNotIn('"build"', (self.root / "calls.jsonl").read_text())
        self.assert_private_console(result)

    def test_missing_stable_key_and_unrelated_service_edit_are_rejected(self):
        self.target["services"]["new-api"]["environment"].pop("TOTP_ENCRYPTION_KEY")
        self.target_path.write_text(json.dumps(self.target).replace('$', '$$'))
        result = self.release()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.state()["image"], OLD)
        self.assert_old_database()
        self.target["services"]["new-api"]["environment"]["TOTP_ENCRYPTION_KEY"] = KEY
        self.target["services"]["tunnel"]["image"] = "modified-tunnel"
        self.target_path.write_text(json.dumps(self.target).replace('$', '$$'))
        # Give the second attempt a different source/release identifier.
        for record in (self.root / "state").iterdir():
            if record.is_dir():
                record.rename(record.with_name("prior-rejected"))
        other = self.release()
        self.assertNotEqual(other.returncode, 0)
        self.assertEqual(self.state()["image"], OLD)
        self.assertNotIn('"build"', (self.root / "calls.jsonl").read_text())

    def test_unconfirmed_stop_never_replaces_database(self):
        result = self.release()
        self.assertEqual(result.returncode, 0)
        record = self.record()
        with closing(sqlite3.connect(self.db)) as db, db:
            db.execute("INSERT INTO payload VALUES ('post-release')")
        self.write_state(self.state() | {"unconfirmed_stop": True})
        failed = self.run_script("mapleai-rollback.sh", record.name)
        self.assertNotEqual(failed.returncode, 0)
        with closing(sqlite3.connect(self.db)) as db, db:
            self.assertEqual(db.execute("SELECT value FROM payload ORDER BY rowid DESC LIMIT 1").fetchone()[0], "post-release")
        self.assertEqual(self.state()["image"], NEW)
        self.assertFalse((record / "rolled-back").exists())

    def test_shutdown_uses_running_budget_and_target_health_is_dependency_aware(self):
        # Empty values have the same default as common.GetEnvOrDefault.
        self.write_state(self.state() | {"env": self.env | {"SHUTDOWN_TIMEOUT_SECONDS": ""}})
        self.target["services"]["new-api"]["environment"]["SHUTDOWN_TIMEOUT_SECONDS"] = "45"
        self.target_path.write_text(json.dumps(self.target).replace('$', '$$'))
        result = self.release()
        self.assertEqual(result.returncode, 0, result.stderr)
        target = json.loads((self.record() / "target.compose.json").read_text())['services']['new-api']
        self.assertEqual(target['stop_grace_period'], '105s')
        self.assertIn('/api/readyz', target['healthcheck']['test'][1])
        rollback = json.loads((self.record() / "rollback.compose.json").read_text())['services']['new-api']
        self.assertNotIn('healthcheck', rollback)
        self.assertNotIn('stop_grace_period', rollback)
        self.assertEqual(self.run_script('mapleai-rollback.sh', self.record().name).returncode, 0)
        calls = [json.loads(line) for line in (self.root / 'calls.jsonl').read_text().splitlines()]
        stops = [args[args.index('--timeout') + 1] for args in calls if args[:2] == ['docker', 'compose'] and 'stop' in args]
        self.assertEqual(stops, ['255', '105'])
        health = [args[-1] for args in calls if args[:2] == ['docker', 'exec'] and 'wget' in args]
        self.assertTrue(health and all(url.endswith('/api/readyz') for url in health))

    def test_rollback_restores_when_application_container_is_absent(self):
        self.assertEqual(self.release().returncode, 0)
        self.write_state(self.state() | {'absent': True, 'running': False})
        restored = self.run_script('mapleai-rollback.sh', self.record().name)
        self.assertEqual(restored.returncode, 0, restored.stderr + self.root.joinpath('state/rollback.log').read_text())
        self.assert_old_database()
        self.assertEqual(self.state()['image'], OLD)

    def test_existing_sqlite_ignores_stale_postgres_metadata(self):
        self.assertEqual(self.release().returncode, 0)
        metadata = self.root / 'stale-postgres.env'
        metadata.write_text('stale-postgres-config\n')
        self.process_env['MAPLEAI_POSTGRES_CONFIG'] = str(metadata)
        restored = self.run_script('mapleai-rollback.sh', self.record().name)
        self.assertEqual(restored.returncode, 0, restored.stderr)
        self.assert_old_database()

    def test_legacy_rollback_falls_back_only_on_missing_route(self):
        self.assertEqual(self.release().returncode, 0)
        self.write_state(self.state() | {'readiness_status': {OLD: 404}})
        restored = self.run_script('mapleai-rollback.sh', self.record().name)
        self.assertEqual(restored.returncode, 0, restored.stderr)
        calls = [json.loads(line) for line in (self.root / 'calls.jsonl').read_text().splitlines()]
        self.assertTrue(any(args[0] == 'sqlite3' and pathlib.Path(native(args[1])).resolve() == self.db.resolve() and args[-1] == 'SELECT 1;' for args in calls))
        self.assertTrue(any(args[:2] == ['docker', 'exec'] and args[-1].endswith('/api/status') for args in calls))

    def test_readiness_failure_cannot_fall_back_to_public_status(self):
        self.assertEqual(self.release().returncode, 0)
        self.write_state(self.state() | {'readiness_status': {OLD: 503}})
        restored = self.run_script('mapleai-rollback.sh', self.record().name)
        self.assertNotEqual(restored.returncode, 0)
        self.assertFalse((self.record() / 'rolled-back').exists())
        calls = [json.loads(line) for line in (self.root / 'calls.jsonl').read_text().splitlines()]
        self.assertFalse(any(args[:2] == ['docker', 'exec'] and args[-1].endswith('/api/status') for args in calls))

    def test_postgres_log_review_changes_only_selected_service_and_never_overwrites(self):
        config = self.config | {'services': self.config['services'] | {
            'database': {'image': 'mirror.example/library/postgres:16.16', 'environment': {'POSTGRES_PASSWORD': SECRET.replace('$', '$$')}, 'volumes': ['data:/var/lib/postgresql/data']}}}
        source, output = self.root / 'postgres.json', self.root / 'review.json'
        source.write_text(json.dumps(config))
        script = HERE.parents[1] / 'prepare-postgres-log-rotation.py'
        prepared = subprocess.run([sys.executable, str(script), str(source), str(output)], capture_output=True, text=True)
        self.assertEqual(prepared.returncode, 0, prepared.stderr)
        target = json.loads(output.read_text())
        self.assertEqual(target['services']['database'].pop('logging'), {'driver': 'json-file', 'options': {'max-size': '20m', 'max-file': '3'}})
        self.assertEqual(target, config)
        self.assertEqual(target['services']['database']['environment']['POSTGRES_PASSWORD'].replace('$$', '$'), SECRET)
        self.assertEqual(json.loads(source.read_text()), config)
        self.assertNotIn(SECRET, prepared.stdout + prepared.stderr)
        previous = output.read_bytes()
        repeated = subprocess.run([sys.executable, str(script), str(source), str(output)], capture_output=True, text=True)
        self.assertNotEqual(repeated.returncode, 0)
        self.assertEqual(output.read_bytes(), previous)
        if os.name != 'nt':
            self.assertEqual(output.stat().st_mode & 0o777, 0o600)


if __name__ == "__main__":
    if len(sys.argv) > 1 and sys.argv[1] in ("git", "docker", "sqlite3"):
        sys.exit(tool_main(sys.argv[1], sys.argv[2:]))
    unittest.main(verbosity=2)
