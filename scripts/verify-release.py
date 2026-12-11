#!/usr/bin/env python3
"""Verify a published image using anonymous, isolated synthetic installations."""
import argparse
import json
import os
from pathlib import Path
import re
import secrets
import socket
import subprocess
import time
import uuid
from validation import Client, Docker, require, write_record

SOURCE = Path(__file__).resolve().parents[1]


def free_port():
    with socket.socket() as connection:
        connection.bind(('127.0.0.1', 0))
        return connection.getsockname()[1]


def config(path):
    return dict(line.split('=', 1) for line in path.read_text().splitlines() if '=' in line and not line.startswith('#'))


def snapshot(client):
    data = {kind: client.request('GET', '/api/v1/'+kind)['list']
            for kind in ['domains', 'servers', 'ssl-monitors', 'groups']}
    for kind in ['domains', 'servers']:
        data[kind+'-renewals'] = client.request('GET', f'/api/v1/{kind}/{data[kind][0]["id"]}/renewals')['list']
    data['notifications'] = client.request('GET', '/api/v1/settings/notifications')
    return data


def normalized_legacy(value):
    if isinstance(value, list):
        return [normalized_legacy(item) for item in value]
    if isinstance(value, dict):
        return {key: item+'T15:59:59.000000000Z' if key.endswith('expires_on') and isinstance(item, str)
                and re.fullmatch(r'\d{4}-\d{2}-\d{2}', item) else normalized_legacy(item)
                for key, item in value.items()}
    return value


def seed(client, legacy=False):
    group = client.request('POST', '/api/v1/groups', {'name': 'Release verification'}, expected=201)
    deadline = '2030-12-11' if legacy else '2030-12-11T23:59:59+08:00'
    domain = client.request('POST', '/api/v1/domains', {'name': 'release-check.example.com',
        'provider': 'Example Provider', 'group_id': group['id'], 'expires_on': deadline,
        'auto_check': False, 'reminder_enabled': False}, expected=201)
    server = client.request('POST', '/api/v1/servers', {'name': 'Release verification server',
        'provider': 'Example Provider', 'ip': '192.0.2.20', 'group_id': group['id'], 'expires_on': deadline,
        'renewal_price': '10.20', 'currency': 'CNY', 'reminder_enabled': False}, expected=201)
    client.request('POST', '/api/v1/ssl-monitors', {'host': 'release-check.example.com', 'alias': 'Release SSL',
        'expiry_mode': 'manual', 'not_after': '2030-12-11T15:59:59Z', 'auto_check': False, 'reminder_enabled': False}, expected=201)
    if not legacy:
        require(domain['expires_on'] == '2030-12-11T15:59:59.000000000Z', 'deadline normalization failed')
        client.request('POST', '/api/v1/servers', {'name': 'Invalid amount', 'renewal_price': '中文'}, expected=422)
        client.request('POST', '/api/v1/servers', {'name': 'Invalid deadline', 'expires_on': '2030-12-11'}, expected=422)
    for kind, asset in [('domains', domain), ('servers', server)]:
        payload = {'request_key': str(uuid.uuid4()), 'mode': 'record', 'renewed_on': '2026-12-11',
            'previous_expires_on': asset['expires_on'], 'expires_on': '2031-12-11' if legacy else '2031-12-11T23:59:59+08:00',
            'price': '10.20', 'currency': 'CNY', 'notes': 'Synthetic release verification'}
        first = client.request('POST', f'/api/v1/{kind}/{asset["id"]}/renewals', payload, expected=201)
        require(client.request('POST', f'/api/v1/{kind}/{asset["id"]}/renewals', payload, expected=201) == first,
                'renewal retry duplicated or changed the result')
        client.request('POST', f'/api/v1/{kind}/{asset["id"]}/management', {'action': 'retire'})
        client.request('POST', f'/api/v1/{kind}/{asset["id"]}/management', {'action': 'restore'})
    notification = client.request('PATCH', '/api/v1/settings/notifications',
        {'enabled': False, 'bark_device_key': 'synthetic-release-verification-key'})
    require(notification['bark_key_configured'] and not notification['enabled'], 'disabled test key was not saved')
    for endpoint in ['dashboard', 'system/status', 'system/diagnostics', 'events', 'jobs']:
        client.request('GET', '/api/v1/'+endpoint)


class Verifier:
    def __init__(self, args):
        native = Docker().run('version', '--format', '{{.Server.Os}}/{{.Server.Arch}}').strip()
        require(native == args.platform, 'requested platform must match Docker daemon native platform')
        self.args = args
        self.identifier = uuid.uuid4().hex[:12]
        args.root.mkdir(parents=True, exist_ok=True, mode=0o700)
        self.directory = args.root/('validation-'+self.identifier)
        self.directory.mkdir(mode=0o700)
        self.record = {'format': 1, 'id': self.identifier, 'status': 'running', 'projects': [],
                       'version': args.version, 'platform': args.platform, 'stage': 'initialize'}
        self.env = os.environ.copy()
        for key in ['APP_IMAGE', 'APP_VERSION', 'APP_PORT', 'APP_BIND_ADDRESS', 'PUBLIC_ORIGIN', 'TRUSTED_PROXIES',
                    'OPERATOR_USERNAME', 'OPERATOR_PASSWORD', 'BUSINESS_TIMEZONE', 'GOMEMLIMIT', 'COMPOSE_PROJECT_NAME',
                    'COMPOSE_ENV_FILES', 'COMPOSE_DISABLE_ENV_FILE', 'COMPOSE_FILE', 'DOCKER_DEFAULT_PLATFORM']:
            self.env.pop(key, None)
        if not self.env.get('DOCKER_HOST'):
            contexts = json.loads(Docker().run('context', 'inspect'))
            self.env['DOCKER_HOST'] = contexts[0]['Endpoints']['docker']['Host']
        anonymous = self.directory/'docker-config'
        anonymous.mkdir(mode=0o700)
        (anonymous/'config.json').write_text('{"auths":{}}')
        self.env.update(DOCKER_CONFIG=str(anonymous))
        self.docker = Docker(self.env)
        self.record_stage('initialize')

    def record_stage(self, stage):
        self.record['stage'] = stage
        write_record(self.directory, self.record)
        print('Release verification: '+stage, flush=True)

    def compose(self, directory, *arguments):
        settings = config(directory/'.env')
        return self.docker.run('compose', '--env-file', str(directory/'.env'), '--project-directory', str(directory),
            '--project-name', settings['COMPOSE_PROJECT_NAME'], '-f', str(directory/'compose.yaml'), *arguments)

    def client(self, directory, version):
        settings = config(directory/'.env')
        client = Client(settings['PUBLIC_ORIGIN'])
        for attempt in range(40):
            try:
                require(client.request('GET', '/health/ready')['status'] == 'ready', 'not ready')
                break
            except (RuntimeError, OSError):
                if attempt == 39:
                    raise
                time.sleep(1)
        client.request('GET', '/api/v1/domains', expected=401)
        client.login(settings['OPERATOR_USERNAME'], settings['OPERATOR_PASSWORD'])
        require(client.request('GET', '/api/v1/system/version')['version'] == version, 'running image version mismatch')
        client.request('POST', '/api/v1/auth/activity', {})
        require(client.request('GET', '/api/v1/settings/preferences')['timezone'] == 'Asia/Shanghai', 'business timezone mismatch')
        return client

    def install(self, suffix, version):
        project = 'infra-expiry-verify-'+self.identifier+suffix
        self.record['projects'].append(project)
        write_record(self.directory, self.record)
        directory = self.directory/project
        port = free_port()
        log = self.directory/(suffix.strip('-')+'-install.log')
        with log.open('w') as output:
            result = subprocess.run(['bash', str(SOURCE/'scripts/install.sh'), '--version', version,
                '--repository', self.args.repository, '--dir', str(directory), '--name', project,
                '--port', str(port), '--origin', f'http://127.0.0.1:{port}'], env=self.env,
                stdout=output, stderr=subprocess.STDOUT, timeout=240)
        require(result.returncode == 0, 'anonymous installer failed; inspect private installation log')
        return directory

    def image_identity(self, directory):
        identifier = self.compose(directory, 'ps', '-q', 'app').strip()
        container = json.loads(self.docker.run('inspect', identifier))[0]
        image = json.loads(self.docker.run('image', 'inspect', container['Image']))[0]
        require(image['Os']+'/'+image['Architecture'] == self.args.platform, 'executed image platform mismatch')
        if self.args.commit:
            require(image['Config']['Labels']['org.opencontainers.image.revision'] == self.args.commit,
                    'image revision does not match tested source')

    def backup(self, directory):
        settings = config(directory/'.env')
        project = settings['COMPOSE_PROJECT_NAME']
        image = settings['APP_IMAGE']
        self.compose(directory, 'stop', 'app')
        backup = project+'_backup'
        self.docker.run('volume', 'create', '--label', 'com.docker.compose.project='+project, backup)
        # /data exists in the image with UID/GID 65532. Volume copy-up preserves that ownership.
        base = ['run', '--rm', '--platform', self.args.platform, '--network', 'none', '--read-only', '--cap-drop', 'ALL',
                '--security-opt', 'no-new-privileges:true']
        raw = self.docker.run(*base, '--mount', f'type=volume,source={project}_data,target=/source',
            '--mount', f'type=volume,source={backup},target=/data', '-e', 'DATA_DIR=/source', '-e', 'TMPDIR=/data',
            image, 'backup', '--output-dir', '/data', '--keep', '0')
        report = json.loads(raw)
        archive = '/backup/'+Path(report['archive']).name
        verified = json.loads(self.docker.run(*base, '--mount', f'type=volume,source={backup},target=/backup',
            '-e', 'TMPDIR=/backup', image, 'verify-backup', '--archive', archive))
        require(verified == report['manifest'], 'backup verification manifest mismatch')
        return report['manifest'], archive

    def round_trip(self, directory, expected):
        settings = config(directory/'.env')
        project = settings['COMPOSE_PROJECT_NAME']
        manifest, archive = self.backup(directory)
        restore = project+'_restore'
        self.docker.run('volume', 'create', '--label', 'com.docker.compose.project='+project, restore)
        restored = json.loads(self.docker.run('run', '--rm', '--platform', self.args.platform, '--network', 'none',
            '--read-only', '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges:true',
            '--mount', f'type=volume,source={project}_backup,target=/backup,readonly',
            '--mount', f'type=volume,source={restore},target=/data', '-e', 'DATA_DIR=/data', settings['APP_IMAGE'],
            'restore', '--archive', archive))
        require(restored == manifest, 'restore manifest or notification key mismatch')
        container = project+'-restored'
        port = settings['APP_PORT']
        self.docker.run('run', '-d', '--name', container, '--label', 'com.docker.compose.project='+project,
            '--platform', self.args.platform, '--read-only', '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges:true',
            '-p', f'127.0.0.1:{port}:8081', '--env-file', str(directory/'.env'), '-e', 'DATA_DIR=/data', '-e', 'ADDRESS=:8081',
            '--mount', f'type=volume,source={restore},target=/data', settings['APP_IMAGE'])
        require(snapshot(self.client(directory, self.args.version)) == expected, 'restored assets or renewal history changed')
        self.docker.run('stop', '--timeout', '50', container)
        return manifest

    def verify(self):
        try:
            self.record_stage('fresh-install')
            fresh = self.install('-new', self.args.version)
            self.image_identity(fresh)
            client = self.client(fresh, self.args.version)
            seed(client)
            html = client.request('GET', '/domains').decode()
            script = re.search(r'src="(/assets/[^\"]+\.js)"', html)
            require(script is not None, 'production frontend entry missing')
            source = client.request('GET', script.group(1)).decode()
            require('sidebar-version' in source and 'github-link' in source, 'production frontend incomplete')
            self.record_stage('fresh-backup-restore')
            self.round_trip(fresh, snapshot(client))
            self.record_stage('upgrade-from-0.1.0')
            previous = self.install('-upgrade', '0.1.0')
            old_client = self.client(previous, '0.1.0')
            seed(old_client, legacy=True)
            expected = normalized_legacy(snapshot(old_client))
            before, _ = self.backup(previous)
            require(before['schema'] == 7, 'upgrade fixture must use schema 7')
            old = config(previous/'.env')
            old['APP_IMAGE'] = self.args.image
            (previous/'.env').write_text(''.join(key+'='+value+'\n' for key, value in old.items()))
            self.compose(previous, 'pull', 'app')
            self.compose(previous, 'up', '-d', '--wait', '--wait-timeout', '120', 'app')
            self.image_identity(previous)
            require(snapshot(self.client(previous, self.args.version)) == expected, 'upgrade changed assets or renewal history')
            self.record_stage('upgraded-backup-restore')
            after = self.round_trip(previous, expected)
            require(after['schema'] == 8 and before['files']['notification.key'] == after['files']['notification.key'],
                    'upgrade schema or original notification key mismatch')
            self.record['status'] = 'passed'
        except BaseException:
            self.record['status'] = 'failed'
            raise
        finally:
            # Stop only this run's synthetic instances; retain failed evidence and data for inspection.
            for project in self.record['projects']:
                for container in self.docker.containers(project):
                    if container['State']['Running']:
                        self.docker.run('stop', '--timeout', '50', container['Id'])
            write_record(self.directory, self.record)
        print(json.dumps({'status': self.record['status'], 'version': self.args.version,
                          'platform': self.args.platform, 'directory': str(self.directory)}))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--version', required=True)
    parser.add_argument('--image', required=True)
    parser.add_argument('--platform', choices=['linux/amd64', 'linux/arm64'], required=True)
    parser.add_argument('--commit', help='expected OCI source revision')
    parser.add_argument('--root', type=Path, required=True, help='private parent for independently marked validation runs')
    args = parser.parse_args()
    require(not args.root.is_symlink() and not args.root.resolve().is_relative_to(SOURCE.resolve()),
            'verification root must be a private directory outside the source repository')
    require(re.fullmatch(r'\d+\.\d+\.\d+', args.version), 'stable version required')
    match = re.fullmatch(r'ghcr\.io/([a-z0-9][a-z0-9-]*/[a-z0-9][a-z0-9_-]*):'+re.escape(args.version), args.image)
    require(match is not None, 'image must be the exact GHCR release version')
    args.repository = match.group(1)
    if args.commit:
        require(re.fullmatch('[a-f0-9]{40}', args.commit), 'full source commit required')
    Verifier(args).verify()


if __name__ == '__main__':
    try:
        main()
    except (RuntimeError, OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
        raise SystemExit('Release verification failed: '+str(error))
