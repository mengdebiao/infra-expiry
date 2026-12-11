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

    def publication(self, failure):
        workflow = (ROOT/'.github/workflows/release.yml').read_text()
        step = workflow.split('      - name: Package and publish release assets\n', 1)[1]
        run = step.split('        run: |\n', 1)[1]
        script = '\n'.join(line[10:] for line in run.splitlines() if line.startswith('          '))
        # The fixture repository is already lowercase; macOS ships Bash 3.
        script = script.replace('${GITHUB_REPOSITORY,,}', '${GITHUB_REPOSITORY}')
        calls = self.repo/'calls'
        calls.write_text('')
        for command in ['python3', 'gh']:
            executable = self.repo/command
            executable.write_text('#!/bin/sh\necho "$*" >> "$CALLS"\n'
                                  'case "$*" in *verify-release.py*) exit "$VERIFY_FAILURE";; esac\n')
            executable.chmod(0o700)
        env = dict(os.environ, PATH=str(self.repo)+':'+os.environ['PATH'], CALLS=str(calls),
                   VERIFY_FAILURE=str(failure), RELEASE_VERSION='0.9.8', RELEASE_TAG='v0.9.8',
                   RELEASE_IMAGE='ghcr.io/example/infra-expiry:0.9.8', RELEASE_COMMIT=self.commit,
                   RUNNER_TEMP=str(self.repo), GITHUB_REPOSITORY='example/infra-expiry')
        result = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', script], cwd=self.repo,
                                env=env, capture_output=True, text=True)
        return result, calls.read_text().splitlines()

    def test_failed_image_verification_prevents_release_creation(self):
        workflow = (ROOT/'.github/workflows/release.yml').read_text()
        publication = workflow.split('\n  publish:\n', 1)[1]
        self.assertIn('needs: [validate, build, verify]', publication)
        self.assertNotIn('if: always()', publication)

    def test_both_architectures_pass_before_packaging_and_publishing(self):
        workflow = (ROOT/'.github/workflows/release.yml').read_text()
        verification = workflow.split('\n  verify:\n', 1)[1].split('\n  publish:\n', 1)[0]
        self.assertIn('runner: ubuntu-26.04\n            platform: linux/amd64', verification)
        self.assertIn('runner: ubuntu-26.04-arm\n            platform: linux/arm64', verification)
        self.assertIn('runs-on: ${{ matrix.runner }}', verification)
        self.assertIn('fail-fast: false', verification)
        self.assertIn('--platform "$RELEASE_PLATFORM"', verification)
        result, calls = self.publication(0)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(calls), 2)
        self.assertIn('package-release.py', calls[0])
        self.assertIn('release create', calls[1])

    def test_existing_image_is_reused_and_only_explicit_not_found_allows_build(self):
        workflow = (ROOT/'.github/workflows/release.yml').read_text()
        step = workflow.split('      - name: Preserve an existing version image\n', 1)[1]
        step = step.split('      - uses: docker/build-push-action', 1)[0]
        run = step.split('        run: |\n', 1)[1]
        script = '\n'.join(line[10:] for line in run.splitlines() if line.startswith('          '))
        executable = self.repo/'docker'
        executable.write_text('#!/bin/sh\necho "$PROBE_ERROR" >&2\nexit "$PROBE_STATUS"\n')
        executable.chmod(0o700)
        for status, error, wanted, output in [(0, '', 0, 'exists=true\n'),
            (1, 'manifest unknown', 0, 'exists=false\n'),
            (1, 'ERROR: ghcr.io/example/infra-expiry:0.9.8: not found', 0, 'exists=false\n'),
            (1, 'registry connection timed out', 1, ''),
            (1, 'credential helper: executable file not found', 1, ''),
            (1, 'proxy endpoint returned 404 Not Found', 1, '')]:
            with self.subTest(error=error):
                target = self.repo/'probe-output'
                target.write_text('')
                env = dict(os.environ, PATH=str(self.repo)+':'+os.environ['PATH'], PROBE_STATUS=str(status),
                    PROBE_ERROR=error, RELEASE_IMAGE='ghcr.io/example/infra-expiry:0.9.8', RUNNER_TEMP=str(self.repo),
                    GITHUB_OUTPUT=str(target))
                result = subprocess.run(['bash', '-e', '-o', 'pipefail', '-c', script], cwd=self.repo,
                    env=env, capture_output=True, text=True)
                self.assertEqual(result.returncode, wanted)
                self.assertEqual(target.read_text(), output)


if __name__ == '__main__':
    unittest.main()
