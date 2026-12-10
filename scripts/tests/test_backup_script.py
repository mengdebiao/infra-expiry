"""Exercise shell failure recovery; the real Docker round-trip runs separately."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / 'backup.sh'

class BackupScriptTests(unittest.TestCase):
    def invoke(self, running=True, failure='', locked=False):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            project = root / 'project'
            project.mkdir()
            (project / 'scripts').mkdir()
            if SCRIPT.exists():
                (project / 'scripts/backup.sh').write_bytes(SCRIPT.read_bytes())
            if locked:
                (project / '.backup-script.lock').mkdir()
            executable = root / 'docker'
            executable.write_text('''#!/usr/bin/env python3
import json, os, pathlib, sys
args=sys.argv[1:]
root=pathlib.Path(os.environ['TEST_STATE'])
with (root/'calls').open('a') as f: f.write(json.dumps(args)+'\\n')
if 'ps' in args:
 if os.environ['TEST_FAILURE']=='ps': sys.exit(19)
 if os.environ['TEST_RUNNING']=='1': print('container-id')
elif 'stop' in args:
 if os.environ['TEST_FAILURE']=='stop': sys.exit(4)
elif 'run' in args:
 if os.environ['TEST_FAILURE']=='backup': sys.exit(7)
 print('{"archive":"/backup/complete.tar.gz"}')
elif 'start' in args:
 if os.environ['TEST_FAILURE']=='start': sys.exit(8)
''')
            executable.chmod(0o700)
            env = dict(os.environ, PATH=str(root) + ':' + os.environ['PATH'], TEST_STATE=str(root),
                       TEST_RUNNING='1' if running else '0', TEST_FAILURE=failure)
            result = subprocess.run(['bash', str(project / 'scripts/backup.sh'), '--dir', str(root / 'private-backups'), '--keep', '2'],
                                    env=env, text=True, capture_output=True)
            calls = [json.loads(line) for line in (root / 'calls').read_text().splitlines()] if (root / 'calls').exists() else []
            return result, calls, (project / '.backup-script.lock').exists()

    def test_running_application_restarted_after_success(self):
        result, calls, locked = self.invoke()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual([next(c for c in ['ps', 'stop', 'run', 'start'] if c in args) for args in calls], ['ps', 'stop', 'run', 'start'])
        self.assertFalse(locked)

    def test_backup_failure_still_restarts_application(self):
        result, calls, locked = self.invoke(failure='backup')
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue(any('start' in args for args in calls))
        self.assertFalse(locked)

    def test_stopped_application_remains_stopped(self):
        result, calls, locked = self.invoke(running=False)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse(any('start' in args or 'stop' in args for args in calls))
        self.assertTrue(any('run' in args for args in calls))
        self.assertFalse(locked)

    def test_stop_failure_attempts_restart(self):
        result, calls, _ = self.invoke(failure='stop')
        self.assertNotEqual(result.returncode, 0)
        self.assertTrue(any('start' in args for args in calls))
        self.assertFalse(any('run' in args for args in calls))

    def test_restart_failure_returns_error(self):
        result, _, _ = self.invoke(failure='start')
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('恢复', result.stderr)

    def test_lock_rejects_second_invocation_without_docker_calls(self):
        result, calls, locked = self.invoke(locked=True)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(calls)
        self.assertTrue(locked)

    def test_status_failure_aborts_without_backup(self):
        result, calls, locked = self.invoke(failure='ps')
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(any('run' in args for args in calls))
        self.assertFalse(locked)

if __name__ == '__main__':
    unittest.main()
