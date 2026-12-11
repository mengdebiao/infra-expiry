"""Shared, bounded release verification and temporary-resource maintenance."""
import http.cookiejar
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import urllib.error
import urllib.request
import uuid

MARKER = '.infra-expiry-validation.json'


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def write_record(directory, record):
    temporary = directory/('.record-'+uuid.uuid4().hex)
    descriptor = os.open(temporary, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    with os.fdopen(descriptor, 'w') as output:
        json.dump(record, output, indent=2)
    temporary.replace(directory/MARKER)


class Client:
    def __init__(self, origin):
        self.origin = origin
        self.csrf = ''
        self.opener = urllib.request.build_opener(urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def request(self, method, path, body=None, expected=200):
        headers = {'Origin': self.origin, 'Accept': 'application/json', 'X-CSRF-Token': self.csrf}
        data = None
        if body is not None:
            headers['Content-Type'] = 'application/json'
            data = json.dumps(body).encode()
        request = urllib.request.Request(self.origin+path, data=data, headers=headers, method=method)
        try:
            response = self.opener.open(request, timeout=15)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            require(response.status == expected, f'{method} {path}: HTTP {response.status}, expected {expected}')
            raw = response.read()
            media = response.headers.get_content_type()
        if media == 'application/json' or media.endswith('+json'):
            value = json.loads(raw)
            return value.get('data', value)
        require(not path.startswith('/api/'), f'{path}: expected JSON, received {media}')
        return raw

    def login(self, username, password):
        result = self.request('POST', '/api/v1/auth/login', {'username': username, 'password': password})
        self.csrf = result['csrf_token']


class Docker:
    def __init__(self, env=None):
        self.env = env or os.environ.copy()

    def run(self, *arguments, timeout=180):
        result = subprocess.run(['docker', *arguments], env=self.env, capture_output=True, text=True, timeout=timeout)
        require(result.returncode == 0, f'Docker {arguments[0]} failed (exit {result.returncode})')
        return result.stdout

    def containers(self, project):
        identifiers = self.run('ps', '-aq', '--filter', 'label=com.docker.compose.project='+project).split()
        return json.loads(self.run('inspect', *identifiers)) if identifiers else []

    def volumes(self, project):
        names = self.run('volume', 'ls', '-q', '--filter', 'label=com.docker.compose.project='+project).split()
        return json.loads(self.run('volume', 'inspect', *names)) if names else []

    def references(self, volume):
        return self.run('ps', '-aq', '--no-trunc', '--filter', 'volume='+volume).split()

    def networks(self, project):
        names = self.run('network', 'ls', '-q', '--filter', 'label=com.docker.compose.project='+project).split()
        return json.loads(self.run('network', 'inspect', *names)) if names else []

    def remove_container(self, identifier):
        self.run('rm', identifier)

    def remove_volume(self, name):
        self.run('volume', 'rm', name)

    def remove_network(self, name):
        self.run('network', 'rm', name)


def owned_resources(directory, record, docker):
    require(isinstance(record, dict), 'invalid validation marker')
    identifier = record.get('id', '')
    require(record.get('format') == 1 and re.fullmatch('[a-f0-9]{12}', identifier), 'invalid validation marker')
    require(directory.name == 'validation-'+identifier, 'directory does not match validation marker')
    require(record.get('status') == 'passed', 'verification has not passed')
    allowed = {'infra-expiry-verify-'+identifier+suffix for suffix in ['-new', '-upgrade']}
    projects = record.get('projects')
    require(isinstance(projects, list) and projects and set(projects) <= allowed, 'unrecognized validation instance')
    containers, volumes, networks = [], [], []
    for project in sorted(set(projects)):
        current = docker.containers(project)
        for container in current:
            require(container['Config']['Labels'].get('com.docker.compose.project') == project, 'container ownership mismatch')
            require(not container['State']['Running'], 'validation container is still running')
            for mount in container.get('Mounts', []):
                if mount['Type'] == 'volume':
                    require(mount['Name'] in {project+suffix for suffix in ['_data', '_backup', '_restore']}, 'unexpected data volume')
                elif mount['Type'] == 'bind':
                    require(Path(mount['Source']).resolve().is_relative_to(directory.resolve()), 'external bind mount')
            containers.append(container['Id'])
        for volume in docker.volumes(project):
            require(volume['Name'] in {project+suffix for suffix in ['_data', '_backup', '_restore']} and volume.get('Labels', {}).get('com.docker.compose.project') == project,
                    'volume ownership mismatch')
            references = set(docker.references(volume['Name']))
            require(references <= {c['Id'] for c in current}, 'data volume is referenced by another container')
            volumes.append(volume['Name'])
        for network in docker.networks(project):
            require(network['Name'] == project+'_default' and network.get('Labels', {}).get('com.docker.compose.project') == project,
                    'network ownership mismatch')
            require(set(network.get('Containers') or {}) <= {c['Id'] for c in current}, 'network is referenced by another container')
            networks.append(network['Name'])
    return containers, volumes, networks


def cleanup(root, docker, apply=False):
    require(root.is_dir() and not root.is_symlink(), 'maintenance root must be a real directory')
    result = {'apply': apply, 'eligible': [], 'removed': [], 'retained': []}
    for directory in sorted(root.iterdir()):
        if not directory.is_dir() or directory.is_symlink():
            continue
        marker = directory/MARKER
        if not marker.is_file() or marker.is_symlink():
            result['retained'].append({'directory': str(directory), 'reason': 'no validation marker'})
            continue
        try:
            require(not any(p.is_symlink() for p in directory.rglob('*')), 'validation directory contains a symlink')
            record = json.loads(marker.read_text())
            containers, volumes, networks = owned_resources(directory, record, docker)
            files = [p for p in directory.rglob('*') if p.is_file()]
            item = {'directory': str(directory), 'files': len(files), 'bytes': sum(p.stat().st_size for p in files),
                    'containers': containers, 'volumes': volumes, 'networks': networks}
            result['eligible'].append(item)
            if apply:
                # Recheck immediately before mutation. Docker refuses removal of running/in-use resources.
                containers, volumes, networks = owned_resources(directory, json.loads(marker.read_text()), docker)
                for identifier in containers:
                    docker.remove_container(identifier)
                for name in volumes:
                    docker.remove_volume(name)
                for name in networks:
                    docker.remove_network(name)
                shutil.rmtree(directory)
                result['removed'].append(item)
        except (RuntimeError, ValueError, KeyError, TypeError, OSError, subprocess.SubprocessError) as error:
            result['retained'].append({'directory': str(directory), 'reason': str(error)})
    return result
