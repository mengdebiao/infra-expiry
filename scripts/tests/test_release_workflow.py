"""Run the release validation step against real local commits and tags."""
import os
from pathlib import Path
import re
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[2]


class ReleaseWorkflowTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.repo = Path(self.temp.name)
        self.git('init', '-q')
        self.git('config', 'user.name', 'Release Fixture')
        self.git('config', 'user.email', 'fixture@example.com')
        self.git('commit', '--allow-empty', '-qm', 'initial fixture')
        self.commit = self.git('rev-parse', 'HEAD').strip()
        self.git('tag', '-a', 'v0.1.0', '-m', 'fixture release')
        workflow = (ROOT/'.github/workflows/release.yml').read_text()
        step = re.search(r'(?ms)^      - id: tag\n(.*?)(?=^  [a-z]|\Z)', workflow).group(1)
        run = step.split('        run: |\n', 1)[1]
        self.script = '\n'.join(line[10:] for line in run.splitlines() if line.startswith('          '))

    def git(self, *args):
        return subprocess.check_output(['git', *args], cwd=self.repo, text=True)

    def validate(self, tag='v0.1.0', event='push', sha=None):
        output = self.repo/'github-output'
        output.write_text('')
        env = dict(os.environ, RELEASE_TAG=tag, RELEASE_EVENT=event,
                   RELEASE_EVENT_SHA=sha or self.commit, GITHUB_OUTPUT=str(output))
        result = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', self.script],
                                cwd=self.repo, env=env, text=True, capture_output=True)
        return result, output.read_text()

    def test_annotated_tag_resolves_to_the_tested_commit(self):
        result, output = self.validate()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(output, f'tag=v0.1.0\ncommit={self.commit}\n')

    def test_manual_retry_resolves_existing_tag(self):
        result, output = self.validate(event='workflow_dispatch', sha='0'*40)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn(f'commit={self.commit}\n', output)

    def test_moved_tag_cannot_publish_a_different_commit_than_the_push_event(self):
        self.git('commit', '--allow-empty', '-qm', 'later fixture')
        self.git('tag', '-f', 'v0.1.0')
        result, output = self.validate()
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(output, '')

    def test_invalid_or_missing_tag_cannot_publish(self):
        for tag in ['main', 'v0.1', 'v0.1.0-beta', 'v0.1.0\ncommit=bad', 'v9.9.9']:
            with self.subTest(tag=tag):
                result, output = self.validate(tag=tag)
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(output, '')


if __name__ == '__main__':
    unittest.main()
