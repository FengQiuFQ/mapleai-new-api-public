#!/usr/bin/env python3
"""Prepare a private compose review file; never apply or restart a service."""
import argparse
import json
import os
import pathlib


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('source', type=pathlib.Path, help='Private docker compose config --format json result')
    parser.add_argument('output', type=pathlib.Path, help='New private review file; must not exist')
    parser.add_argument('--service', help='PostgreSQL service; otherwise detect its unique image')
    args = parser.parse_args()
    config = json.loads(args.source.read_text())
    services = config['services']
    candidates = [name for name, service in services.items()
                  if service.get('image', '').split('@')[0].rsplit('/', 1)[-1].split(':')[0] == 'postgres']
    name = args.service
    if name is None:
        if len(candidates) != 1:
            parser.error('Specify the PostgreSQL service when image detection is ambiguous.')
        name = candidates[0]
    if name not in services:
        parser.error('The selected service does not exist.')
    services[name]['logging'] = {'driver': 'json-file', 'options': {'max-size': '20m', 'max-file': '3'}}
    # Resolved config contains literal dollar signs; escape them for compose reload.
    payload = (json.dumps(config, indent=2).replace('$', '$$') + '\n').encode()
    # O_EXCL also rejects existing files and symlinks. Original compose stays intact.
    descriptor = os.open(args.output, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(descriptor, 'wb') as output:
        output.write(payload)
    print(json.dumps({'service': name, 'driver': 'json-file', 'max_size': '20m', 'max_files': 3, 'applied': False}))


if __name__ == '__main__':
    main()
