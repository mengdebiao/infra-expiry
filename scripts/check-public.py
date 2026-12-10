#!/usr/bin/env python3
"""Audit tracked files or all reachable history, printing locations without private values."""
import argparse
import json
from pathlib import Path
import re
import subprocess


def git(*args):
    return subprocess.check_output(['git', *args])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--ref', help='audit every commit reachable from this ref, rather than working files')
    parser.add_argument('--deny-values', type=Path, help='private JSON array of literal values to exclude')
    args = parser.parse_args()
    denied = json.loads(args.deny_values.read_text()) if args.deny_values else []
    if not isinstance(denied, list) or not all(isinstance(x, str) and x for x in denied):
        parser.error('deny-values must be an array of nonempty strings')
    private_env = Path('.env')
    if private_env.is_file():
        for line in private_env.read_text().splitlines():
            if line.startswith('OPERATOR_PASSWORD='):
                value = line.split('=', 1)[1].strip().strip('"\'')
                if len(value) >= 12:
                    denied.append(value)
    findings = set()

    def inspect(name, content):
        path = Path(name)
        private_env_name = path.name == '.env' or (path.name.startswith('.env.') and path.name != '.env.example')
        private_report = path.name.startswith(('credentials', 'acceptance')) and path.suffix == '.json'
        if (name.startswith(('.superpowers/', 'docs/superpowers/', 'docs/acceptance-', 'data/', 'bin/')) or
                private_env_name or private_report or '.sqlite' in path.name or path.suffix in {'.db', '.key', '.log'} or
                name in {'scripts/acceptance.py', 'docs/naming.md'} or path.name.endswith('.tar.gz')):
            findings.add((name, 0, 'private artifact in version control'))
        text = content.decode('utf-8', errors='replace')
        for line_number, line in enumerate(text.splitlines(), 1):
            if re.search(r'/(?:Users|home)/[^/\s]+/', line):
                findings.add((name, line_number, 'machine-specific home path'))
            if any(value in line for value in denied):
                findings.add((name, line_number, 'private literal value'))
            if re.search(r'-----BEGIN (?:RSA |EC |OPENSSH )?PRIVATE KEY-----', line):
                findings.add((name, line_number, 'private key material'))

    count = 0
    if args.ref:
        pairs = set()
        for commit in git('rev-list', args.ref).decode().splitlines():
            for entry in git('ls-tree', '-rz', '--full-tree', commit).split(b'\0'):
                if not entry:
                    continue
                metadata, name = entry.split(b'\t', 1)
                mode, kind, oid = metadata.split()
                if kind == b'blob':
                    pairs.add((name.decode(), oid.decode()))
        blobs = {}
        for name, oid in sorted(pairs):
            if oid not in blobs:
                blobs[oid] = git('cat-file', 'blob', oid)
            inspect(name, blobs[oid])
        count = len(pairs)
    else:
        for raw in git('ls-files', '-z').split(b'\0'):
            if not raw:
                continue
            name = raw.decode()
            path = Path(name)
            if path.is_symlink():
                findings.add((name, 0, 'symlink requires manual review'))
            elif path.is_file():
                inspect(name, path.read_bytes())
            count += 1
    for name, line, issue in sorted(findings):
        print(json.dumps({'file': name, 'line': line, 'issue': issue}, ensure_ascii=False))
    print(f'Audited {count} file versions; {len(findings)} findings. Values are never printed.')
    raise SystemExit(1 if findings else 0)


if __name__ == '__main__':
    main()
