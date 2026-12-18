"""Render private PostgreSQL release files without printing credentials."""
import json
import os
import pathlib
import re
import secrets
import sys
import urllib.parse


def prepare(record):
    old = json.loads((record / 'previous.inspect.json').read_text())[0]
    postgres = json.loads((record / 'postgres.inspect.json').read_text())[0]
    config = json.loads((record / 'compose.json').read_text().replace('$$', '$'))
    target_config = json.loads((record / 'target.input.json').read_text().replace('$$', '$'))

    def unchanged(compose):
        result = json.loads(json.dumps(compose))
        for key in ('environment', 'image', 'env_file', 'logging', 'command'):
            result['services']['new-api'].pop(key, None)
        return result

    assert unchanged(config) == unchanged(target_config), 'Unrelated runtime configuration must remain unchanged.'
    current_service = config['services']['new-api']
    target_service = target_config['services']['new-api']
    journal_logging = {'driver': 'journald', 'options': {'tag': 'mapleai-app'}}
    if target_service.get('logging') != current_service.get('logging'):
        assert target_service.get('logging') == journal_logging, 'Only the local journal logging migration is allowed.'
    if target_service.get('command') != current_service.get('command'):
        assert target_service.get('command') == ['--log-dir='] and target_service.get('logging') == journal_logging, 'Only disabling duplicate file output with journal logging is allowed.'
    previous = dict(item.split('=', 1) for item in old['Config']['Env'])
    service = target_config['services']['new-api']
    target = previous | {key: str(value) for key, value in service.get('environment', {}).items() if value is not None}
    assert old['State']['Running'], 'Production service must be running before release.'
    assert old['Config']['Labels']['com.docker.compose.service'] == 'new-api', 'Unexpected service identity.'
    assert old['Config']['Labels']['com.docker.compose.project'] == config['name'], 'Unexpected compose project.'
    network = os.environ['MAPLEAI_POSTGRES_NETWORK']
    assert network in old['NetworkSettings']['Networks'] and network in postgres['NetworkSettings']['Networks'], 'Production database network mismatch.'
    assert postgres['State']['Running'], 'PostgreSQL must be running.'
    assert not any(postgres['NetworkSettings'].get('Ports', {}).values()), 'PostgreSQL must have no published ports.'
    dsn = urllib.parse.urlsplit(previous.get('SQL_DSN', ''))
    assert dsn.scheme in ('postgres', 'postgresql'), 'Existing PostgreSQL deployment is required.'
    assert dsn.hostname == os.environ['MAPLEAI_POSTGRES_HOST'] and (dsn.port or 5432) == 5432, 'Unexpected database host.'
    assert urllib.parse.unquote(dsn.path) == '/' + os.environ['MAPLEAI_POSTGRES_DATABASE'], 'Unexpected database name.'
    assert urllib.parse.unquote(dsn.username or '') == os.environ['MAPLEAI_POSTGRES_APP_USER'], 'Unexpected database role.'
    assert target.get('SQL_DSN') == previous['SQL_DSN'], 'Database connection changes require a separate cutover.'
    assert not target.get('LOG_SQL_DSN') or target['LOG_SQL_DSN'] == previous['SQL_DSN'], 'Separate log databases require a separate release procedure.'
    for key in ('SESSION_SECRET', 'CRYPTO_SECRET', 'TOTP_ENCRYPTION_KEY'):
        assert target.get(key, '') == previous.get(key, ''), 'Stable authentication keys must remain unchanged.'
    assert previous.get('SESSION_SECRET', '').strip(), 'A stable SESSION_SECRET is required.'
    assert re.fullmatch('[0-9a-fA-F]{64}', previous.get('TOTP_ENCRYPTION_KEY', '')), 'A stable TOTP_ENCRYPTION_KEY is required.'
    assert re.fullmatch('sha256:[0-9a-f]{64}', old['Image']), 'Missing previous immutable image.'
    assert all('\n' not in value and '\r' not in value for value in target.values()), 'Multiline environment requires explicit review.'
    (record / 'previous.image').write_text(old['Image'] + '\n')
    revision = old['Config']['Labels'].get('org.opencontainers.image.revision', '')
    (record / 'previous.sha').write_text(revision if re.fullmatch('[0-9a-f]{40}', revision) else 'unknown')
    (record / 'previous.env').write_text(''.join(key + '=' + value + '\n' for key, value in previous.items()))
    rollback = json.loads(json.dumps(config))
    rollback['services']['new-api']['image'] = old['Image']
    rollback['services']['new-api']['environment'] = previous
    rollback['services']['new-api'].pop('env_file', None)
    (record / 'rollback.compose.json').write_text(json.dumps(rollback).replace('$', '$$'))
    service['environment'] = target
    service.pop('env_file', None)
    service['healthcheck'] = {'test': ['CMD-SHELL', 'wget -q -T 3 -O - http://127.0.0.1:3000/api/readyz | grep -Eq \'"success"[[:space:]]*:[[:space:]]*true\''], 'interval': '30s', 'timeout': '5s', 'retries': 3}
    service['stop_grace_period'] = str(2 * max(0, int(target.get('SHUTDOWN_TIMEOUT_SECONDS') or '120')) + 15) + 's'
    (record / 'target.compose.json').write_text(json.dumps(target_config).replace('$', '$$'))
    shadow_name = os.environ['PG_SHADOW']
    # Only this short-lived role can authenticate from the isolated application.
    # It owns its clone, has no grants on production, and cannot create roles/DBs.
    shadow_password = secrets.token_hex(32)
    shadow_dsn = 'postgresql://' + shadow_name + ':' + shadow_password + '@' + dsn.hostname + ':5432/' + shadow_name + '?sslmode=disable'
    shadow = target | {'NODE_TYPE': 'master', 'SQL_DSN': shadow_dsn, 'LOG_SQL_DSN': '', 'REDIS_CONN_STRING': '', 'BACKUP_ENABLED': 'false', 'BATCH_UPDATE_ENABLED': 'false', 'ENABLE_PPROF': 'false'}
    (record / 'shadow.env').write_text(''.join(key + '=' + value + '\n' for key, value in shadow.items()))
    # Use the actual running container's budget, not compose defaults or a
    # hard-coded policy that production has not yet validated.
    runtime = old.get('HostConfig', {})
    arguments = []
    for name, flag in (('Memory', '--memory'), ('MemoryReservation', '--memory-reservation'), ('MemorySwap', '--memory-swap'), ('PidsLimit', '--pids-limit')):
        value = runtime.get(name) or 0
        assert type(value) is int and value >= -1, 'Invalid production container resource limit.'
        if value > 0 or name == 'MemorySwap' and value == -1:
            arguments.extend((flag, str(value)))
    nanos = runtime.get('NanoCpus') or 0
    assert type(nanos) is int and nanos >= 0, 'Invalid production CPU limit.'
    if nanos:
        arguments.extend(('--cpus', f'{nanos // 1000000000}.{nanos % 1000000000:09d}'))
    if any(value in ('no-new-privileges', 'no-new-privileges=true', 'no-new-privileges:true') for value in runtime.get('SecurityOpt') or []):
        arguments.extend(('--security-opt', 'no-new-privileges:true'))
    for capability in runtime.get('CapDrop') or []:
        assert re.fullmatch('[A-Z][A-Z0-9_]*', capability), 'Invalid production dropped capability.'
        arguments.extend(('--cap-drop', capability))
    (record / 'shadow.runtime.args').write_bytes(b''.join(argument.encode() + b'\0' for argument in arguments))


if __name__ == '__main__':
    record = pathlib.Path(sys.argv[2])
    if sys.argv[1] == 'prepare':
        prepare(record)
    elif sys.argv[1] == 'create-shadow':
        env = dict(line.split('=', 1) for line in (record / 'shadow.env').read_text().splitlines())
        dsn = urllib.parse.urlsplit(env['SQL_DSN'])
        # Names and password contain only validated alphanumeric/underscore/hex.
        name = os.environ['PG_SHADOW']
        password = dsn.password
        assert re.fullmatch('[a-z0-9_]{1,63}', name) and re.fullmatch('[0-9a-f]{64}', password)
        print(f'CREATE ROLE "{name}" LOGIN PASSWORD \'{password}\' NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION;')
        print(f'CREATE DATABASE "{name}" OWNER "{name}" TEMPLATE template0;')
        print(f'REVOKE ALL ON DATABASE "{name}" FROM PUBLIC;')
