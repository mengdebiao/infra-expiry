"""Exercise installation with a Docker boundary double; real deployment is checked separately."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]


class InstallScriptTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.target = self.root / 'installation with spaces'
        docker = self.root / 'docker'
        docker.write_text('''#!/usr/bin/env python3
import json,os,pathlib,sys
args=sys.argv[1:]
with (pathlib.Path(os.environ['INSTALL_TEST_ROOT'])/'calls').open('a') as f:
 f.write(json.dumps(args)+'\\n')
if 'build' in args or 'up' in args:
 with (pathlib.Path(os.environ['INSTALL_TEST_ROOT'])/'compose-env').open('a') as f:
  f.write(json.dumps({k:os.environ.get(k) for k in ['APP_IMAGE','APP_PORT','OPERATOR_PASSWORD']})+'\\n')
if args[:2]==['volume','inspect']: sys.exit(0 if os.environ.get('TEST_COLLISION') else 1)
if 'up' in args and os.environ.get('TEST_UP_FAILURE'): sys.exit(17)
''')
        docker.chmod(0o700)
        self.env = dict(os.environ, PATH=str(self.root)+':'+os.environ['PATH'], INSTALL_TEST_ROOT=str(self.root))

    def invoke(self, *extra):
        return subprocess.run(['bash', str(ROOT/'scripts/install.sh'), '--build', '--dir', str(self.target),
                               '--name', 'infra-expiry-test', '--port', '18081', *extra],
                              env=self.env, text=True, capture_output=True)

    def test_initial_install_creates_private_credentials_without_printing_password(self):
        result = self.invoke('--origin', 'https://expiry.example.com')
        self.assertEqual(result.returncode, 0, result.stderr)
        env = (self.target/'.env').read_text()
        password = next(line.split('=', 1)[1] for line in env.splitlines() if line.startswith('OPERATOR_PASSWORD='))
        self.assertGreaterEqual(len(password), 32)
        self.assertNotIn(password, result.stdout+result.stderr)
        self.assertEqual((self.target/'.env').stat().st_mode & 0o777, 0o600)
        self.assertIn('PUBLIC_ORIGIN=https://expiry.example.com', env)
        self.assertIn('COMPOSE_PROJECT_NAME=infra-expiry-test', env)
        self.assertFalse((self.target/'data').exists())
        calls = (self.root/'calls').read_text()
        self.assertIn('"--wait"', calls)

    def test_repeat_preserves_credentials_and_configuration(self):
        result = self.invoke()
        self.assertEqual(result.returncode, 0, result.stderr)
        before = (self.target/'.env').read_bytes()
        result = self.invoke('--origin', 'https://other.example.com')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(before, (self.target/'.env').read_bytes())

    def test_image_install_provides_executable_backup_command(self):
        # Keep the real installer and downloaded script; replace network and Docker boundaries.
        curl = self.root / 'curl'
        curl.write_text('''#!/usr/bin/env python3
import os,pathlib,sys
args=sys.argv[1:]
url=next(arg for arg in args if arg.startswith('https://raw.githubusercontent.com/'))
relative=url.split('/', 6)[6]
destination=pathlib.Path(args[args.index('-o')+1])
destination.write_bytes((pathlib.Path(os.environ['INSTALL_SOURCE_ROOT'])/relative).read_bytes())
''')
        curl.chmod(0o700)
        self.env['INSTALL_SOURCE_ROOT'] = str(ROOT)
        command = ['bash', str(ROOT/'scripts/install.sh'), '--dir', str(self.target),
                   '--name', 'infra-expiry-test', '--port', '18081']
        result = subprocess.run(command, env=self.env, text=True, capture_output=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        backup = self.target/'scripts/backup.sh'
        self.assertTrue(os.access(backup, os.X_OK), 'Downloaded backup command must be executable')
        help_result = subprocess.run([str(backup), '--help'], env=self.env, text=True, capture_output=True)
        self.assertEqual(help_result.returncode, 0, help_result.stderr)
        self.assertIn('用法', help_result.stdout)

    def test_rejects_origin_with_credentials_path_or_environment_injection(self):
        for origin in ['https://user:pass@example.com', 'https://example.com/path', 'https://example.com\nSECRET=value',
                       'https://example.com/$HOME', 'https://example.com?x=1']:
            result = self.invoke('--origin', origin)
            self.assertNotEqual(result.returncode, 0, origin)
            self.assertFalse((self.target/'.env').exists())

    def test_rejects_existing_unrelated_directory(self):
        self.target.mkdir()
        (self.target/'keep').write_text('user data')
        result = self.invoke()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual((self.target/'keep').read_text(), 'user data')
        self.assertFalse((self.target/'.env').exists())

    def test_rejects_existing_named_volume_before_initialization(self):
        self.env['TEST_COLLISION'] = '1'
        result = self.invoke()
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.target/'.env').exists())

    def test_failed_start_keeps_config_for_diagnosis(self):
        self.env['TEST_UP_FAILURE'] = '1'
        result = self.invoke()
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue((self.target/'.env').exists())
        self.assertIn('logs', result.stderr)

    def test_invalid_port_does_not_write_any_configuration(self):
        result = self.invoke('--port', '99999')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse((self.target/'.env').exists())

    def test_explicit_build_proxy_is_passed_only_to_build_and_not_saved_in_config(self):
        proxy = 'http://host.docker.internal:7890'
        result = self.invoke('--build-proxy', proxy)
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = [json.loads(line) for line in (self.root/'calls').read_text().splitlines()]
        build = next(call for call in calls if 'build' in call)
        self.assertIn('HTTPS_PROXY='+proxy, build)
        self.assertNotIn(proxy, (self.target/'.env').read_text())

    def test_shell_application_environment_cannot_override_instance_config(self):
        self.env.update(APP_IMAGE='other-project:production', APP_PORT='9999', OPERATOR_PASSWORD='wrong-environment-password')
        result = self.invoke()
        self.assertEqual(result.returncode, 0, result.stderr)
        observed = [json.loads(line) for line in (self.root/'compose-env').read_text().splitlines()]
        self.assertTrue(observed)
        self.assertTrue(all(value is None for row in observed for value in row.values()), observed)


if __name__ == '__main__':
    unittest.main()
