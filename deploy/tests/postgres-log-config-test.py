import importlib.util
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

source = os.environ.get('MAPLE_CONFIG_TEST_PATH', Path(__file__).parents[1] / 'mapleai-postgres-config.py')
spec = importlib.util.spec_from_file_location('config', source)
config = importlib.util.module_from_spec(spec)
spec.loader.exec_module(config)


class LoggingConfiguration(unittest.TestCase):
    def prepare(self, change):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            env = {'SQL_DSN': 'postgresql://app:synthetic@db:5432/app', 'SESSION_SECRET': 'synthetic-session-secret', 'TOTP_ENCRYPTION_KEY': 'a' * 64}
            old = {'Image': 'sha256:' + '1' * 64, 'Config': {'Env': [k + '=' + v for k, v in env.items()], 'Labels': {'com.docker.compose.service': 'new-api', 'com.docker.compose.project': 'new-api'}}, 'State': {'Running': True}, 'NetworkSettings': {'Networks': {'dbnet': {}}}, 'HostConfig': {}}
            pg = {'State': {'Running': True}, 'NetworkSettings': {'Networks': {'dbnet': {}}, 'Ports': {}}}
            compose = {'name': 'new-api', 'services': {'new-api': {'image': old['Image'], 'environment': env, 'logging': {'driver': 'json-file', 'options': {'max-size': '20m', 'max-file': '3'}}, 'command': ['--log-dir', '/app/logs'], 'mem_limit': '2g'}}}
            target = json.loads(json.dumps(compose))
            change(target['services']['new-api'])
            for name, data in [('previous.inspect.json', [old]), ('postgres.inspect.json', [pg]), ('compose.json', compose), ('target.input.json', target)]:
                (root / name).write_text(json.dumps(data))
            with patch.dict(os.environ, {'MAPLEAI_POSTGRES_NETWORK': 'dbnet', 'MAPLEAI_POSTGRES_HOST': 'db', 'MAPLEAI_POSTGRES_DATABASE': 'app', 'MAPLEAI_POSTGRES_APP_USER': 'app', 'PG_SHADOW': 'shadow_test'}):
                config.prepare(root)
            return json.loads((root / 'target.compose.json').read_text())

    def test_existing_configuration_still_passes(self):
        result = self.prepare(lambda service: None)
        self.assertEqual(result['services']['new-api']['logging']['driver'], 'json-file')

    def test_journal_migration_can_disable_duplicate_file_output(self):
        def migrate(service):
            service['logging'] = {'driver': 'journald', 'options': {'tag': 'mapleai-app'}}
            service['command'] = ['--log-dir=']
        result = self.prepare(migrate)
        self.assertEqual(result['services']['new-api']['logging']['driver'], 'journald')

    def test_empty_command_leaves_default_file_output_and_is_rejected(self):
        def incomplete_migration(service):
            service['logging'] = {'driver': 'journald', 'options': {'tag': 'mapleai-app'}}
            service['command'] = []
        with self.assertRaises(AssertionError):
            self.prepare(incomplete_migration)

    def test_other_logging_sinks_are_rejected(self):
        with self.assertRaises(AssertionError):
            self.prepare(lambda service: service.update(logging={'driver': 'fluentd'}))

    def test_arbitrary_command_is_rejected(self):
        with self.assertRaises(AssertionError):
            self.prepare(lambda service: service.update(command=['sh', '-c', 'echo synthetic']))

    def test_resource_budget_change_still_requires_separate_review(self):
        with self.assertRaises(AssertionError):
            self.prepare(lambda service: service.update(mem_limit='4g'))


if __name__ == '__main__':
    unittest.main(verbosity=2)
