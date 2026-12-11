import hashlib
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]


class ReleasePackageTests(unittest.TestCase):
    def test_requested_version_updates_installer_and_all_compose_entries(self):
        with tempfile.TemporaryDirectory() as temporary:
            result = subprocess.run(['python3', str(ROOT/'scripts/package-release.py'), '--version', '0.9.8',
                                     '--output', temporary], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            root = Path(temporary)
            self.assertIn('version=0.9.8\n', (root/'install.sh').read_text())
            self.assertIn('ghcr.io/mengdebiao/infra-expiry:0.9.8',
                          (root/'infra-expiry-1panel-compose-0.9.8.yaml').read_text())
            with tarfile.open(root/'infra-expiry-deploy-0.9.8.tar.gz') as tar:
                for name in ['compose.yaml', '1panel-compose.yaml', '.env.example']:
                    self.assertIn('ghcr.io/mengdebiao/infra-expiry:0.9.8',
                                  tar.extractfile('infra-expiry/'+name).read().decode(), name)

    def test_release_provides_panel_compose_as_checked_attachment_and_in_deployment_package(self):
        with tempfile.TemporaryDirectory() as temporary:
            result = subprocess.run(['python3', str(ROOT/'scripts/package-release.py'), '--version', '0.2.0',
                                     '--repository', 'example/infra-expiry', '--output', temporary], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            root = Path(temporary)
            self.assertEqual({p.name for p in root.iterdir()}, {
                'infra-expiry-deploy-0.2.0.tar.gz', 'infra-expiry-1panel-compose-0.2.0.yaml',
                'install.sh', 'SHA256SUMS',
            }, 'Release must contain only the supported image deployment artifacts')
            attachment = root/'infra-expiry-1panel-compose-0.2.0.yaml'
            self.assertTrue(attachment.is_file(), 'Release must provide a copyable 1Panel Compose attachment')
            content = attachment.read_bytes()
            self.assertIn(b'ghcr.io/example/infra-expiry:0.2.0', content)
            self.assertNotIn(b'ghcr.io/mengdebiao/', content)
            with tarfile.open(root/'infra-expiry-deploy-0.2.0.tar.gz') as tar:
                self.assertEqual(tar.extractfile('infra-expiry/1panel-compose.yaml').read(), content)
            self.assertIn(hashlib.sha256(content).hexdigest()+'  '+attachment.name, (root/'SHA256SUMS').read_text())

    def test_packages_only_allowlisted_files_and_pin_image_to_version(self):
        with tempfile.TemporaryDirectory() as temporary:
            result = subprocess.run(['python3', str(ROOT/'scripts/package-release.py'), '--version', '0.2.0',
                                     '--repository', 'example/infra-expiry', '--output', temporary], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            root = Path(temporary)
            for archive in root.glob('*.tar.gz'):
                with tarfile.open(archive) as tar:
                    names = tar.getnames()
                    self.assertTrue(names)
                    self.assertFalse(any(n.startswith('/') or '..' in Path(n).parts for n in names))
                    self.assertFalse(any(n.endswith('/.env') or '.superpowers' in n or 'acceptance-' in n or n.endswith('.sqlite') for n in names))
                    compose = next(n for n in names if n.endswith('compose.yaml') or n.endswith('docker-compose.yml'))
                    text = tar.extractfile(compose).read().decode()
                    self.assertIn('ghcr.io/example/infra-expiry:0.2.0', text)
                    self.assertNotIn('mengdebiao', text)
            sums = (root/'SHA256SUMS').read_text()
            for archive in root.glob('*.tar.gz'):
                self.assertIn(hashlib.sha256(archive.read_bytes()).hexdigest()+'  '+archive.name, sums)

    def test_rejects_invalid_repository_and_version(self):
        for args in [['--version', '../unsafe'], ['--repository', 'user/repo\nKEY=value']]:
            result = subprocess.run(['python3', str(ROOT/'scripts/package-release.py'), *args], capture_output=True)
            self.assertNotEqual(result.returncode, 0)


if __name__ == '__main__':
    unittest.main()
