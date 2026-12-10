import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]


@unittest.skipUnless(shutil.which('docker'), 'Docker Compose CLI required for deployment configuration checks')
class DeploymentComposeTests(unittest.TestCase):
    def test_pasted_panel_password_preserves_quotes_and_literal_backslashes(self):
        password = r'''fixture-only-pass\q\n"and'quote'''
        text = (ROOT/'deploy/1panel/compose.yaml').read_text()
        # Fill the quoted placeholder as a user would, following the documented single-quote escaping.
        text, count = re.subn(r'''(?m)^(\s*OPERATOR_PASSWORD:\s*)(['"])\2(.*)$''',
                             lambda m: m[1]+m[2]+password.replace("'", "''")+m[2]+m[3], text)
        self.assertEqual(count, 1)
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            (root/'compose.yaml').write_text(text)
            (root/'empty.env').write_text('')
            result = subprocess.run(['docker', 'compose', '--env-file', str(root/'empty.env'),
                                     '-p', 'infra-expiry-password-fixture', '-f', str(root/'compose.yaml'),
                                     'config', '--format', 'json'], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            services = json.loads(result.stdout)['services']
            self.assertEqual(len(services), 1)
            self.assertEqual(next(iter(services.values()))['environment']['OPERATOR_PASSWORD'], password)

    def test_panel_and_standard_deployments_render_data_mounts_and_origin(self):
        with tempfile.TemporaryDirectory() as temporary:
            directory = Path(temporary)
            empty = directory/'empty.env'
            empty.write_text('')
            panel = directory/'panel-compose.yaml'
            panel.write_text((ROOT/'deploy/1panel/compose.yaml').read_text()
                             .replace('127.0.0.1:18090:8081', '127.0.0.1:18082:8081')
                             .replace("OPERATOR_PASSWORD: ''", "OPERATOR_PASSWORD: 'fixture-only-random-password'"))
            for file in [ROOT/'deploy/compose.yaml', panel]:
                env = dict(os.environ, OPERATOR_PASSWORD='fixture-only-random-password', OPERATOR_USERNAME='admin',
                           COMPOSE_PROJECT_NAME='infra-expiry-compose-test',
                           PUBLIC_ORIGIN='https://expiry.example.com', APP_PORT='18082',
                           APP_IMAGE='ghcr.io/mengdebiao/infra-expiry:0.1.0')
                result = subprocess.run(['docker', 'compose', '--env-file', str(empty), '-p', 'infra-expiry-compose-test',
                                         '-f', str(file), 'config', '--format', 'json'], env=env, capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stderr)
                config = json.loads(result.stdout)
                self.assertEqual(len(config['services']), 1)
                app = next(iter(config['services'].values()))
                self.assertEqual(app['environment']['PUBLIC_ORIGIN'], 'https://expiry.example.com')
                self.assertNotIn('COOKIE_SECURE', app['environment'])
                self.assertEqual(app['ports'][0]['host_ip'], '127.0.0.1')
                self.assertEqual(str(app['ports'][0]['published']), '18082')
                self.assertTrue(app['read_only'])
                self.assertEqual(app['volumes'][0]['target'], '/data')
                self.assertEqual(app['healthcheck']['test'], ['CMD', '/server', 'health'])
                if file == panel:
                    self.assertEqual(app['volumes'][0]['type'], 'bind')
                    self.assertEqual(app['volumes'][0]['source'], '/opt/projects/infra-expiry/data')
                    self.assertFalse(config.get('volumes'))
                    self.assertEqual(set(app['networks']), {'1panel-network'})
                    self.assertTrue(config['networks']['1panel-network']['external'])
                    self.assertEqual(config['networks']['1panel-network']['name'], '1panel-network')
                else:
                    self.assertEqual(app['volumes'][0]['type'], 'volume')
                    self.assertEqual(config['volumes']['data']['name'], 'infra-expiry-compose-test_data')

    def test_manual_deploy_requires_an_explicit_instance_name(self):
        with tempfile.NamedTemporaryFile() as empty:
            env = dict(os.environ, OPERATOR_PASSWORD='fixture-only-random-password')
            env.pop('COMPOSE_PROJECT_NAME', None)
            result = subprocess.run(['docker', 'compose', '--env-file', empty.name,
                                     '-f', str(ROOT/'deploy/compose.yaml'), 'config'],
                                    env=env, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('COMPOSE_PROJECT_NAME', result.stderr)


if __name__ == '__main__':
    unittest.main()
