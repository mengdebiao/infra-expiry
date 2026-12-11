import http.server
import json
import os
from pathlib import Path
import sys
import tempfile
import threading
import unittest
import subprocess

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from validation import Client, Docker, cleanup, require, write_record


class ClientTests(unittest.TestCase):
    def test_problem_responses_are_checked_without_disclosing_body_or_password(self):
        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                body = json.dumps({'detail': 'synthetic-secret-not-for-logs'}).encode()
                self.send_response(401)
                self.send_header('Content-Type', 'application/problem+json')
                self.end_headers()
                self.wfile.write(body)

        server = http.server.ThreadingHTTPServer(('127.0.0.1', 0), Handler)
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        client = Client(f'http://127.0.0.1:{server.server_port}')
        client.request('GET', '/api/v1/domains', expected=401)
        with self.assertRaises(RuntimeError) as error:
            client.request('GET', '/api/v1/domains')
        self.assertNotIn('synthetic-secret', str(error.exception))

    def test_require_is_not_disabled_by_python_optimization(self):
        with self.assertRaises(RuntimeError):
            require(False, 'wrong version')

    def test_verification_refuses_to_write_private_artifacts_into_source_tree(self):
        root = Path(__file__).resolve().parents[2]
        destination = root/'validation-must-not-be-created'
        result = subprocess.run([sys.executable, str(root/'scripts/verify-release.py'), '--version', '0.2.3',
            '--image', 'ghcr.io/example/infra-expiry:0.2.3', '--platform', 'linux/amd64', '--root', str(destination)],
            capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(destination.exists())

    def test_verification_rejects_a_foreign_architecture_before_installing(self):
        root = Path(__file__).resolve().parents[2]
        with tempfile.TemporaryDirectory() as temporary:
            fixture = Path(temporary)
            docker = fixture/'docker'
            docker.write_text('#!/bin/sh\ncase "$1" in\n'
                              'version) echo linux/amd64;;\n'
                              'context) echo \'[{"Endpoints":{"docker":{"Host":"unix:///synthetic.sock"}}}]\';;\n'
                              'esac\n')
            docker.chmod(0o700)
            destination = fixture/'private-verification'
            env = dict(os.environ, PATH=str(fixture)+':'+os.environ['PATH'])
            result = subprocess.run([sys.executable, str(root/'scripts/verify-release.py'), '--version', '0.2.4',
                '--image', 'ghcr.io/example/infra-expiry:0.2.4', '--platform', 'linux/arm64', '--root', str(destination)],
                env=env, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('must match Docker daemon native platform', result.stderr)
            self.assertFalse(destination.exists())


class DockerFixture:
    def __init__(self, project, running=False, foreign_reference=False):
        self.project = project
        self.running = running
        self.foreign_reference = foreign_reference
        self.removed = []

    def containers(self, project):
        return [{'Id': 'owned-container', 'State': {'Running': self.running},
                 'Config': {'Labels': {'com.docker.compose.project': self.project}},
                 'Mounts': [{'Type': 'volume', 'Name': project+'_data'}]}]

    def volumes(self, project):
        return [{'Name': project+'_data', 'Labels': {'com.docker.compose.project': self.project}}]

    def references(self, volume):
        return ['other-project-container'] if self.foreign_reference else ['owned-container']

    def networks(self, project):
        return [{'Name': project+'_default', 'Labels': {'com.docker.compose.project': project},
                 'Containers': {}}]

    def remove_container(self, identifier):
        self.removed.append(('container', identifier))

    def remove_volume(self, name):
        self.removed.append(('volume', name))

    def remove_network(self, name):
        self.removed.append(('network', name))


class CleanupTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.identifier = '0123456789ab'
        self.directory = self.root/('validation-'+self.identifier)
        self.directory.mkdir()
        self.project = 'infra-expiry-verify-'+self.identifier+'-new'
        self.record = {'format': 1, 'id': self.identifier, 'status': 'passed', 'projects': [self.project]}
        write_record(self.directory, self.record)
        (self.directory/'synthetic-backup.tar.gz').write_bytes(b'synthetic archive')
        self.docker = DockerFixture(self.project)

    def test_preview_preserves_every_file_and_resource(self):
        result = cleanup(self.root, self.docker, apply=False)
        self.assertEqual(len(result['eligible']), 1)
        self.assertTrue(self.directory.exists())
        self.assertEqual(self.docker.removed, [])

    def test_apply_only_removes_successful_marked_validation(self):
        unmarked = self.root/'real-instance-backups'
        unmarked.mkdir()
        (unmarked/'backup.tar.gz').write_bytes(b'keep this backup')
        result = cleanup(self.root, self.docker, apply=True)
        self.assertEqual(len(result['removed']), 1)
        self.assertFalse(self.directory.exists())
        self.assertEqual((unmarked/'backup.tar.gz').read_bytes(), b'keep this backup')
        self.assertEqual(self.docker.removed, [('container', 'owned-container'), ('volume', self.project+'_data'),
                                              ('network', self.project+'_default')])

    def test_real_docker_id_lengths_do_not_block_owned_volume_cleanup(self):
        identifier = 'a'*64

        class RealisticDocker(DockerFixture, Docker):
            def containers(self, project):
                containers = super().containers(project)
                containers[0]['Id'] = identifier
                return containers

            references = Docker.references

            def run(self, *arguments):
                return identifier if '--no-trunc' in arguments else identifier[:12]

        docker = RealisticDocker(self.project)
        result = cleanup(self.root, docker, apply=True)
        self.assertEqual(len(result['removed']), 1)
        self.assertFalse(self.directory.exists())

    def test_shared_or_unrecognized_networks_prevent_any_removal(self):
        for condition in ['foreign_endpoint', 'foreign_label', 'unexpected_name']:
            with self.subTest(condition=condition):
                docker = DockerFixture(self.project)
                network = docker.networks(self.project)[0]
                if condition == 'foreign_endpoint':
                    network['Containers'] = {'f'*64: {'Name': 'another-project'}}
                elif condition == 'foreign_label':
                    network['Labels']['com.docker.compose.project'] = 'another-project'
                else:
                    network['Name'] = 'shared-network'
                docker.networks = lambda project: [network]
                result = cleanup(self.root, docker, apply=True)
                self.assertEqual(result['removed'], [])
                self.assertTrue(self.directory.exists())
                self.assertEqual(docker.removed, [])

    def test_failed_running_and_foreign_referenced_instances_are_retained(self):
        for condition in ['failed', 'running', 'foreign']:
            with self.subTest(condition=condition):
                record = dict(self.record, status='failed' if condition == 'failed' else 'passed')
                write_record(self.directory, record)
                docker = DockerFixture(self.project, condition == 'running', condition == 'foreign')
                result = cleanup(self.root, docker, apply=True)
                self.assertEqual(result['removed'], [])
                self.assertTrue(self.directory.exists())
                self.assertEqual(docker.removed, [])

    def test_symlink_or_current_instance_marker_cannot_expand_cleanup_scope(self):
        (self.directory/'outside').symlink_to(self.root, target_is_directory=True)
        self.assertEqual(cleanup(self.root, self.docker, apply=True)['removed'], [])
        (self.directory/'outside').unlink()
        write_record(self.directory, dict(self.record, projects=['infra-expiry']))
        self.assertEqual(cleanup(self.root, self.docker, apply=True)['removed'], [])
        self.assertEqual(self.docker.removed, [])

    def test_malformed_marker_is_retained_without_stopping_other_inspections(self):
        write_record(self.directory, ['not a validation record'])
        result = cleanup(self.root, self.docker, apply=True)
        self.assertEqual(result['removed'], [])
        self.assertTrue(self.directory.exists())


if __name__ == '__main__':
    unittest.main()
