import json
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[1]/'check-public.py'


class PublicAuditTests(unittest.TestCase):
    def test_private_filename_variants_are_rejected_but_example_env_is_allowed(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            subprocess.run(['git', 'init', '-q', str(root)], check=True)
            private_names = ['.env.production', 'credentials-export.json', 'app.sqlite-wal', 'acceptance-report.json']
            for name in private_names+['.env.example']:
                (root/name).write_text('fixture content')
            subprocess.run(['git', '-C', str(root), 'add', '.'], check=True)
            result = subprocess.run(['python3', str(SCRIPT)], cwd=root, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            for name in private_names:
                self.assertIn(name, result.stdout)
            self.assertNotIn('"file": ".env.example"', result.stdout)

    def test_reports_files_without_printing_private_values_and_checks_history(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            subprocess.run(['git', 'init', '-q', str(root)], check=True)
            subprocess.run(['git', '-C', str(root), 'config', 'user.name', 'Test'], check=True)
            subprocess.run(['git', '-C', str(root), 'config', 'user.email', 'test@example.invalid'], check=True)
            secret = 'synthetic-private-value-for-audit'
            (root/'README.md').write_text(secret)
            (root/'.superpowers').mkdir()
            (root/'.superpowers/report.md').write_text('internal report')
            subprocess.run(['git', '-C', str(root), 'add', '.'], check=True)
            subprocess.run(['git', '-C', str(root), 'commit', '-qm', 'fixture'], check=True)
            private = root/'deny.json'
            private.write_text(json.dumps([secret]))
            result = subprocess.run(['python3', str(SCRIPT), '--deny-values', str(private)], cwd=root, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn(secret, result.stdout+result.stderr)
            self.assertIn('README.md', result.stdout)
            self.assertIn('.superpowers/report.md', result.stdout)
            (root/'README.md').write_text('public content')
            subprocess.run(['git', '-C', str(root), 'rm', '-qr', '.superpowers'], check=True)
            subprocess.run(['git', '-C', str(root), 'add', 'README.md'], check=True)
            subprocess.run(['git', '-C', str(root), 'commit', '-qm', 'clean current tree'], check=True)
            result = subprocess.run(['python3', str(SCRIPT), '--ref', 'HEAD', '--deny-values', str(private)], cwd=root, capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertNotIn(secret, result.stdout+result.stderr)
            self.assertIn('README.md', result.stdout)


if __name__ == '__main__':
    unittest.main()
